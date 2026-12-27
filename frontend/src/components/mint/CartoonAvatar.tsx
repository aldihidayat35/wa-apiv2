import { cn } from '../../lib/utils';

const AVATAR_SLOTS = 'abcdefghijklmnopqrstuvwxyz0123456789';

function resolveAvatarSlot(name?: string, seed?: string): string {
  const candidates = [(name || '').trim(), (seed || '').trim()];
  for (const raw of candidates) {
    if (!raw) continue;
    const match = raw.toLowerCase().match(/[a-z0-9]/);
    if (match) return match[0];
  }
  const fallback = (name || seed || 'ping').trim();
  let hash = 0;
  for (let i = 0; i < fallback.length; i++) {
    hash = (hash * 31 + fallback.charCodeAt(i)) >>> 0;
  }
  return AVATAR_SLOTS[hash % AVATAR_SLOTS.length];
}

export function CartoonAvatar({
  seed,
  name,
  size = 42,
  className,
}: {
  seed?: string;
  name?: string;
  size?: number;
  className?: string;
}) {
  const slot = resolveAvatarSlot(name, seed);

  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full border-2 border-ink bg-paper',
        className
      )}
      style={{ width: size, height: size }}
      aria-hidden="true"
    >
      <img
        src={`/avatars/avatar-${slot}.svg`}
        alt=""
        width={size}
        height={size}
        loading="lazy"
        decoding="async"
        className="block h-full w-full object-cover"
      />
    </span>
  );
}
