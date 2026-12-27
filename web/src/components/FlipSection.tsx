// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect, useRef, type ReactNode } from "react";

import { cn } from "@/lib/utils";

/*
 * Vertical page-flip, scrubbed by scroll (not a one-shot reveal):
 * as a section enters from the bottom it unfolds around its top edge
 * like a notebook page turning down (rotateX 46deg -> 0), rests flat
 * while being read, then tips away around its bottom edge as it
 * leaves the top. Scrolling back reverses it. A shade overlay
 * deepens with the angle so the turn reads even on glass panels.
 * prefers-reduced-motion: no transform at all, content just sits.
 */
const ENTER_DEG = 46;
const EXIT_DEG = -30;

function flipAngle(rect: DOMRect, vh: number): number {
  // Entry: top edge travels from viewport bottom to 30% height.
  const enter = (vh - rect.top) / (vh * 0.7);
  if (enter < 1) return ENTER_DEG * (1 - Math.max(0, enter));
  // Exit: bottom edge travels from 45% height to above the top.
  const exit = (vh * 0.45 - rect.bottom) / (vh * 0.45);
  if (exit > 0) return EXIT_DEG * Math.min(1, exit);
  return 0;
}

export function FlipSection({
  children,
  className,
  id,
}: {
  children: ReactNode;
  className?: string;
  id?: string;
}) {
  const ref = useRef<HTMLElement>(null);
  const innerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const el = ref.current;
    const inner = innerRef.current;
    if (!el || !inner) return;
    if (typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;

    let raf = 0;
    let ticking = false;
    const update = () => {
      ticking = false;
      const rect = el.getBoundingClientRect();
      const angle = flipAngle(rect, window.innerHeight);
      inner.style.transform = `perspective(1200px) rotateX(${angle.toFixed(2)}deg)`;
      inner.style.transformOrigin = angle >= 0 ? "50% 0%" : "50% 100%";
      inner.style.setProperty("--flip-shade", String(Math.min(0.55, Math.abs(angle) / 80)));
      el.dataset.flipAngle = angle.toFixed(1);
    };
    const onScroll = () => {
      if (!ticking) {
        ticking = true;
        raf = requestAnimationFrame(update);
      }
    };
    update();
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", onScroll);
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", onScroll);
    };
  }, []);

  return (
    <section ref={ref} id={id} className={cn("flip-section", className)}>
      <div ref={innerRef} className="flip-inner">
        {children}
      </div>
    </section>
  );
}
