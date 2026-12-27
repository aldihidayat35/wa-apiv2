package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const SessionCookieName = "ping_session"

type Principal struct {
	SessionID  uuid.UUID `json:"-"`
	UserID     uuid.UUID `json:"id"`
	Email      string    `json:"email"`
	FullName   string    `json:"full_name"`
	Phone      string    `json:"phone"`
	Role       string    `json:"role"`
	AvatarSeed string    `json:"avatar_seed"`
	Skills     []string  `json:"skills,omitempty"`
}

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func PrincipalFromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(*Principal)
	return p, ok && p != nil
}

func HashPassword(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func VerifyPassword(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

func GenerateToken(nBytes int) (raw string, hash string, err error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	raw = hex.EncodeToString(buf)
	return raw, HashToken(raw), nil
}

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func ExtractToken(r *http.Request) string {
	if c, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return strings.TrimSpace(c.Value)
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" && r.URL.Path == "/ws" {
		return q
	}
	return ""
}

type Service struct {
	pool         *pgxpool.Pool
	ttl          time.Duration
	cookieSecure bool
}

func NewService(pool *pgxpool.Pool, ttl time.Duration, cookieSecure bool) *Service {
	if ttl <= 0 {
		ttl = 168 * time.Hour
	}
	return &Service{pool: pool, ttl: ttl, cookieSecure: cookieSecure}
}

func (s *Service) CreateSession(ctx context.Context, userID uuid.UUID, userAgent string) (rawToken string, expiresAt time.Time, err error) {
	raw, hash, err := GenerateToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	expiresAt = time.Now().UTC().Add(s.ttl)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, token_hash, user_agent, expires_at)
		VALUES ($1, $2, $3, $4, $5)
	`, uuid.New(), userID, hash, userAgent, expiresAt)
	if err != nil {
		return "", time.Time{}, err
	}
	return raw, expiresAt, nil
}

func (s *Service) AuthenticateRequest(ctx context.Context, r *http.Request) (*Principal, bool) {
	raw := ExtractToken(r)
	if raw == "" {
		return nil, false
	}
	hash := HashToken(raw)
	var p Principal
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, u.id, u.email, u.full_name, u.phone, u.role, u.avatar_seed
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > NOW()
		  AND u.is_active = TRUE
		LIMIT 1
	`, hash).Scan(&p.SessionID, &p.UserID, &p.Email, &p.FullName, &p.Phone, &p.Role, &p.AvatarSeed)
	if err != nil {
		return nil, false
	}
	if p.Role == "worker" {
		rows, err := s.pool.Query(ctx, `SELECT skill_code FROM worker_skills WHERE user_id = $1 ORDER BY skill_code ASC`, p.UserID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var sk string
				if err := rows.Scan(&sk); err == nil {
					p.Skills = append(p.Skills, sk)
				}
			}
		}
	}
	return &p, true
}

func (s *Service) RevokeToken(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET revoked_at = NOW() WHERE token_hash = $1 AND revoked_at IS NULL`, HashToken(rawToken))
	return err
}

func (s *Service) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}

func (s *Service) SetSessionCookie(w http.ResponseWriter, rawToken string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure,
		Expires:  expiresAt,
	})
}

func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure,
		MaxAge:   -1,
	})
}

func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.AuthenticateRequest(r.Context(), r)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized","message":"Sesi tidak valid atau telah berakhir"}`))
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

func RequireRoles(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(roles))
	for _, r := range roles {
		allowed[r] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized","message":"Silakan masuk terlebih dahulu"}`))
				return
			}
			if _, ok := allowed[p.Role]; !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden","message":"Anda tidak memiliki akses ke sumber daya ini"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
