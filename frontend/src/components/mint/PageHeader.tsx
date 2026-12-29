import React from 'react';
import { Link } from 'react-router-dom';
import { ArrowLeft } from 'lucide-react';
import { cn } from '../../lib/utils';

type IconTone = 'mint' | 'lemon' | 'lilac' | 'paper';

const TONE_CLASS: Record<IconTone, string> = {
  mint: 'bg-mint',
  lemon: 'bg-lemon',
  lilac: 'bg-lilac',
  paper: 'bg-paper',
};

interface PageHeaderProps {
  icon: React.ReactNode;
  iconTone?: IconTone;
  title: string;
  subtitle: string;
  actions?: React.ReactNode;
  backLink?: { to: string; label: string };
  className?: string;
}

export function PageHeader({
  icon,
  iconTone = 'lemon',
  title,
  subtitle,
  actions,
  backLink,
  className,
}: PageHeaderProps) {
  return (
    <div className={cn('space-y-2', className)}>
      {backLink && (
        <Link
          to={backLink.to}
          className="inline-flex items-center gap-1 rounded-full border-2 border-ink bg-paper px-3 py-1 text-[11px] font-black text-ink shadow-pop-sm transition-colors hover:bg-lemon-soft"
        >
          <ArrowLeft className="h-3.5 w-3.5" strokeWidth={2.6} />
          {backLink.label}
        </Link>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-center gap-3">
          <span
            className={cn(
              'flex h-12 w-12 shrink-0 items-center justify-center rounded-[14px] border-2 border-ink text-ink shadow-pop-sm sm:h-[52px] sm:w-[52px]',
              TONE_CLASS[iconTone]
            )}
          >
            {icon}
          </span>
          <div className="min-w-0">
            <h1 className="text-xl font-black leading-tight text-ink sm:text-2xl">{title}</h1>
            <p className="mt-0.5 text-xs font-semibold leading-snug text-ink/70 sm:text-[13px]">{subtitle}</p>
          </div>
        </div>
        {actions && <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">{actions}</div>}
      </div>
    </div>
  );
}
