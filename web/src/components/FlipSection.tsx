// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect, useRef, useState, type ReactNode } from "react";
import { cn } from "@/lib/utils";

/* Vertical page-flip reveal: section rotates in around its top edge
   like a notebook page turning down, once, on scroll into view.
   Disabled under prefers-reduced-motion (CSS) and without JS/IO the
   content is simply visible (state starts revealed if IO missing). */
export function FlipSection({children,className,id}:{children:ReactNode;className?:string;id?:string}){
  const ref=useRef<HTMLElement>(null);
  const [shown,setShown]=useState(()=>typeof IntersectionObserver==="undefined");
  useEffect(()=>{
    const el=ref.current; if(!el||shown) return;
    const io=new IntersectionObserver(([e])=>{ if(e.isIntersecting){setShown(true); io.disconnect();} },{threshold:0.12,rootMargin:"0px 0px -8% 0px"});
    io.observe(el); return ()=>io.disconnect();
  },[shown]);
  return <section ref={ref} id={id} className={cn("flip-section",shown&&"flip-shown",className)}>{children}</section>;
}
