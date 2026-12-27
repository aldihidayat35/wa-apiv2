import { Link } from 'react-router-dom';
import { AlertTriangle, ArrowRight } from 'lucide-react';
import type { GatewayStatus } from '../../lib/api';
import { formatTimeID } from '../../lib/utils';

export function PaperPlaneBanner({
  name,
  pendingTotal,
  gateway,
  timezone = 'Asia/Jakarta',
}: {
  name: string;
  pendingTotal: number;
  gateway: GatewayStatus | null;
  timezone?: string;
}) {
  const isOffline = gateway !== null && !gateway.connected;

  return (
    <section className="relative mb-5" aria-label="Ringkasan sambutan">
      {/* Shifted lemon comic backing layer with halftone dots */}
      <div
        className="pointer-events-none absolute -left-2 -top-2 bottom-2 right-2 rounded-[16px] border-2 border-ink bg-lemon halftone-lemon"
        aria-hidden="true"
      />

      {/* Foreground Mint Banner Card */}
      <div className="relative overflow-hidden rounded-[16px] border-2 border-ink bg-mint px-5 py-4 shadow-pop sm:px-7 sm:py-5">
        {/* Right-side Mint Pop comic illustration (decorative, non-focusable) */}
        <img
          src="/assets/banner-right-art.png"
          alt=""
          aria-hidden="true"
          draggable={false}
          className="pointer-events-none absolute -bottom-1 right-2 hidden h-[122px] w-auto max-w-[270px] select-none object-contain sm:block lg:right-4 lg:h-[136px] lg:max-w-[330px]"
        />

        <div className="relative z-10 flex flex-col gap-3 sm:flex-row sm:items-center sm:gap-5">
          {/* Green WhatsApp Cat Mascot */}
          <div className="hidden shrink-0 sm:block" aria-hidden="true">
            <img
              src="/assets/mascot-cat.png"
              alt=""
              draggable={false}
              className="h-[92px] w-[92px] select-none object-contain drop-shadow-[2px_3px_0px_rgba(16,16,15,0.28)] lg:h-[108px] lg:w-[108px]"
            />
          </div>

          <div className="min-w-0 flex-1 pr-0 sm:pr-56 lg:pr-72">
            <h1 className="text-[30px] font-black leading-[1.08] tracking-tight text-ink sm:text-[42px] lg:text-[46px]">
              Halo, {name}!
            </h1>
            {isOffline ? (
              <div className="mt-1.5 inline-flex flex-wrap items-center gap-2 rounded-lg border-2 border-ink bg-danger-bg px-3 py-1 text-sm font-bold text-danger">
                <AlertTriangle className="h-4 w-4 shrink-0" strokeWidth={2.5} />
                <span>
                  Gateway WhatsApp terputus (sinkron terakhir: {formatTimeID(gateway?.last_sync_at, timezone)} WIB). Data bisnis tetap aman & aktif.
                </span>
              </div>
            ) : (
              <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[15px] font-bold text-ink/90 sm:text-base">
                <span>Semua operasional WhatsApp-mu aman, terhubung, dan berjalan lancar.</span>
                {pendingTotal > 0 && (
                  <Link
                    to="/actions"
                    className="pop-focus inline-flex items-center gap-1 rounded-full border-2 border-ink bg-lemon px-2.5 py-0.5 text-xs font-extrabold text-ink shadow-pop-sm hover:bg-lemon-soft"
                  >
                    {pendingTotal} Perlu Tindakan
                    <ArrowRight className="h-3.5 w-3.5" strokeWidth={2.6} />
                  </Link>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </section>
  );
}
