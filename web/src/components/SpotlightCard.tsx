// SPDX-License-Identifier: AGPL-3.0-only
import { useRef, type PointerEvent, type ReactNode } from "react";
import { cn } from "@/lib/utils";

/* Mouse-tracking spotlight glow card (adapted concept from 21st.dev
   spotlight-card; original implementation). Glow follows pointer via
   CSS custom properties; touch/reduced-motion users get static glass. */
export function SpotlightCard({children,className}:{children:ReactNode;className?:string}){
  const ref=useRef<HTMLDivElement>(null);
  function onMove(e:PointerEvent<HTMLDivElement>){
    const el=ref.current; if(!el) return;
    const r=el.getBoundingClientRect();
    el.style.setProperty("--spot-x", `${e.clientX-r.left}px`);
    el.style.setProperty("--spot-y", `${e.clientY-r.top}px`);
  }
  return <div ref={ref} onPointerMove={onMove} className={cn("spotlight-card glass",className)}>{children}</div>;
}
