// SPDX-License-Identifier: AGPL-3.0-only
import { useTranslation } from "react-i18next";

/*
 * Sources-and-models ring: tiles orbit the PaGR mark, then the same
 * set hands off into a scrolling strip below. Pure CSS motion;
 * static under prefers-reduced-motion.
 */
export function SourceRing() {
  const { t } = useTranslation();
  const tiles = [
    t("landing.ring.pdf"),
    t("landing.ring.video"),
    t("landing.ring.link"),
    t("landing.ring.notes"),
    t("landing.ring.chatgpt"),
    t("landing.ring.openrouter"),
    t("landing.ring.meta"),
    t("landing.ring.onDevice"),
  ];

  return (
    <div>
      <div
        className="relative mx-auto aspect-square w-full max-w-[26rem]"
        aria-hidden="true"
      >
        <div className="absolute inset-[6%] rounded-full border border-border" />
        <div className="absolute inset-0 flex items-center justify-center">
          <img
            src="/logo-icon.png"
            alt=""
            width={96}
            height={96}
            className="size-24 rounded-3xl object-cover shadow-2xl"
          />
        </div>
        <div className="ring-spin absolute inset-0">
          {tiles.map((label, i) => {
            const angle = (360 / tiles.length) * i;
            return (
              <div
                key={label}
                className="absolute left-1/2 top-1/2"
                style={{
                  transform: `rotate(${angle}deg) translateY(calc(var(--ring-r) * -1)) rotate(${-angle}deg)`,
                }}
              >
                <span className="ring-tile glass-strong block whitespace-nowrap rounded-full px-3.5 py-2 text-xs font-semibold">
                  {label}
                </span>
              </div>
            );
          })}
        </div>
      </div>

      <div className="marquee-mask mt-10 overflow-hidden" aria-hidden="true">
        <div className="marquee flex w-max gap-3 pr-3">
          {[...tiles, ...tiles].map((label, i) => (
            <span
              key={`${label}-${i}`}
              className="glass whitespace-nowrap rounded-full px-4 py-2 text-sm font-medium text-muted-foreground"
            >
              {label}
            </span>
          ))}
        </div>
      </div>
      <p className="sr-only">{tiles.join(", ")}</p>
    </div>
  );
}
