import type { AppBranding } from '../../lib/branding';
import { cn } from '../../lib/utils';

interface BrandMarkProps {
  branding: AppBranding;
  variant: 'header' | 'drawer' | 'login';
  className?: string;
}

export function BrandMark({ branding, variant, className }: BrandMarkProps) {
  const name = branding.app_name || 'Ping!';
  const hasLogo = Boolean(branding.has_logo && branding.logo_url);

  if (variant === 'login') {
    return (
      <div className={cn('flex flex-col items-center', className)}>
        {hasLogo && (
          <img
            src={branding.logo_url}
            alt={name}
            className="mb-3 h-16 w-16 rounded-[18px] border-2 border-ink bg-paper p-1.5 object-contain shadow-pop sm:h-20 sm:w-20"
          />
        )}
        <div className="pop-wordmark pr-2 text-[42px] leading-none sm:text-[52px]">{name}</div>
      </div>
    );
  }

  return (
    <span className={cn('inline-flex min-w-0 items-center gap-2', className)}>
      {hasLogo && (
        <img
          src={branding.logo_url}
          alt={name}
          className={cn(
            'shrink-0 rounded-[10px] border-2 border-ink bg-paper p-0.5 object-contain shadow-pop-sm',
            variant === 'drawer' ? 'h-9 w-9' : 'h-8 w-8 sm:h-9 sm:w-9'
          )}
        />
      )}
      <span
        className={cn(
          'pop-wordmark truncate leading-none',
          variant === 'drawer'
            ? 'max-w-[175px] pr-1.5 text-[22px]'
            : 'max-w-[165px] pr-1.5 text-[22px] sm:max-w-[230px] sm:text-[30px]'
        )}
      >
        {name}
      </span>
    </span>
  );
}
