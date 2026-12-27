-- name: ListCustomers :many
SELECT c.id, c.wa_jid, c.phone, c.name, c.avatar_seed, c.latest_source,
       c.referred_by_affiliate_id, c.created_at, c.updated_at,
       COUNT(o.id)::bigint AS total_orders,
       COUNT(o.id) FILTER (WHERE o.status IN ('draft', 'awaiting_initial_payment', 'active'))::bigint AS active_orders
FROM customers c
LEFT JOIN orders o ON o.customer_id = c.id
GROUP BY c.id
ORDER BY c.updated_at DESC;

-- name: GetCustomerByID :one
SELECT id, wa_jid, phone, name, avatar_seed, latest_source,
       referred_by_affiliate_id, first_paid_order_id, created_at, updated_at
FROM customers
WHERE id = $1
LIMIT 1;

-- name: ListOrdersByCustomer :many
SELECT id, order_code, title, status, payment_status,
       total_amount, discount_amount, net_amount, dp_percent, dp_amount,
       paid_amount, remaining_amount, deadline_at, is_repeat_order, needs_owner_price,
       created_at, updated_at
FROM orders
WHERE customer_id = $1
ORDER BY created_at DESC;

-- name: ListRecentConversations :many
SELECT cv.id, cv.customer_id, c.name AS customer_name, c.phone AS customer_phone,
       c.avatar_seed, cv.ai_mode, cv.unread_count,
       cv.last_message_at, cv.last_message_preview, cv.active_order_id
FROM conversations cv
JOIN customers c ON c.id = cv.customer_id
ORDER BY cv.last_message_at DESC NULLS LAST
LIMIT $1;

-- name: ListNotificationsByUser :many
SELECT id, user_id, title, body, category, object_type, object_id, is_read, created_at
FROM notifications
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2;

-- name: MarkNotificationRead :exec
UPDATE notifications
SET is_read = TRUE
WHERE id = $1 AND user_id = $2;
