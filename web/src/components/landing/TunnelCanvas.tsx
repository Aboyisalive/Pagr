// SPDX-License-Identifier: AGPL-3.0-only
import { useEffect, useRef } from "react";

import { useUiStore } from "@/store/ui";

/*
 * Original three.js light tunnel for the landing page: points arranged
 * in a cylinder the camera drifts through, warping (roll + FOV) with
 * scroll progress and velocity. Crimson/blush palette in both themes.
 * Lazy-loaded so three.js stays out of the app bundle; fewer points
 * and a capped pixel ratio on small screens; a single static frame
 * under prefers-reduced-motion; pauses while the tab is hidden.
 */
export function TunnelCanvas({
  fillContainer = false,
}: { fillContainer?: boolean } = {}) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const theme = useUiStore((state) => state.theme);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    let disposed = false;
    let cleanup: (() => void) | undefined;

    // Decoration only: never download three.js for reduced-motion or
    // data-saver visitors, and let first paint win for everyone else.
    const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? false;
    const saveData = Boolean(
      (navigator as { connection?: { saveData?: boolean } }).connection
        ?.saveData,
    );
    if (reduced || saveData) return;

    void (async () => {
      await new Promise<void>((resolve) => {
        const idle = (
          window as {
            requestIdleCallback?: (
              cb: () => void,
              opts?: { timeout: number },
            ) => number;
          }
        ).requestIdleCallback;
        if (idle) {
          idle(() => resolve(), { timeout: 1500 });
        } else {
          window.setTimeout(resolve, 350);
        }
      });
      if (disposed) return;
      const THREE = await import("three");
      if (disposed) return;

      const small =
        (fillContainer && canvas.clientWidth > 0
          ? canvas.clientWidth
          : window.innerWidth) < 640;
      const renderer = new THREE.WebGLRenderer({
        canvas,
        alpha: true,
        antialias: false,
      });
      renderer.setPixelRatio(Math.min(window.devicePixelRatio, 1.25));
      const scene = new THREE.Scene();
      const camera = new THREE.PerspectiveCamera(62, 1, 0.1, 120);
      camera.position.z = 14;

      const count = small ? 1100 : 2400;
      const positions = new Float32Array(count * 3);
      const colors = new Float32Array(count * 3);
      const palette =
        theme === "dark"
          ? ["#c8102e", "#e0455f", "#a97a83", "#edeae6", "#7a061c"]
          : ["#a50d26", "#c8102e", "#d98a97", "#7a061c", "#b98a92"];
      const color = new THREE.Color();
      for (let i = 0; i < count; i++) {
        const angle = Math.random() * Math.PI * 2;
        const radius = 5.6 + Math.pow(Math.random(), 0.7) * 9;
        positions[i * 3] = Math.cos(angle) * radius;
        positions[i * 3 + 1] = Math.sin(angle) * radius;
        positions[i * 3 + 2] = -Math.random() * 90 + 10;
        color.set(palette[Math.floor(Math.random() * palette.length)]);
        colors[i * 3] = color.r;
        colors[i * 3 + 1] = color.g;
        colors[i * 3 + 2] = color.b;
      }
      const geometry = new THREE.BufferGeometry();
      geometry.setAttribute(
        "position",
        new THREE.BufferAttribute(positions, 3),
      );
      geometry.setAttribute("color", new THREE.BufferAttribute(colors, 3));
      const material = new THREE.PointsMaterial({
        size: small ? 0.075 : 0.07,
        vertexColors: true,
        transparent: true,
        opacity: theme === "dark" ? 0.62 : 0.42,
        depthWrite: false,
        blending:
          theme === "dark" ? THREE.AdditiveBlending : THREE.NormalBlending,
      });
      const points = new THREE.Points(geometry, material);
      scene.add(points);

      const resize = () => {
        // Landing (default): size to the viewport, as before. Auth
        // visual half (fillContainer): size to the panel the canvas
        // actually occupies, so the tunnel is not squished/faint.
        const width =
          fillContainer && canvas.clientWidth > 0
            ? canvas.clientWidth
            : window.innerWidth;
        const height =
          fillContainer && canvas.clientHeight > 0
            ? canvas.clientHeight
            : window.innerHeight;
        renderer.setSize(width, height, false);
        camera.aspect = width / height;
        camera.updateProjectionMatrix();
      };
      resize();
      window.addEventListener("resize", resize);
      const observer =
        fillContainer && typeof ResizeObserver === "function"
          ? new ResizeObserver(resize)
          : undefined;
      observer?.observe(canvas);

      let raf = 0;
      let lastScroll = window.scrollY;
      let velocity = 0;
      // Damped state: scroll input is eased toward, never applied raw,
      // so the tunnel glides instead of jittering with wheel ticks.
      // Damping is frame-rate independent (exp decay on real dt).
      let smoothProgress = 0;
      let smoothWarp = 0;
      let elapsed = 0;
      let lastNow = performance.now();
      const frame = (now: number) => {
        if (disposed) return;
        const dt = Math.min(0.05, (now - lastNow) / 1000);
        lastNow = now;
        elapsed += dt;
        const t = elapsed;
        const max = Math.max(
          1,
          document.documentElement.scrollHeight - window.innerHeight,
        );
        const progress = Math.min(1, window.scrollY / max);
        velocity += (window.scrollY - lastScroll - velocity) * 0.05;
        lastScroll = window.scrollY;
        const warp = Math.max(-1, Math.min(1, velocity / 90));
        const ease = 1 - Math.exp(-dt * 3.2);
        smoothProgress += (progress - smoothProgress) * ease;
        smoothWarp += (warp - smoothWarp) * (1 - Math.exp(-dt * 2.4));
        points.rotation.z = t * 0.008 + smoothProgress * 0.7;
        points.rotation.x = Math.sin(t * 0.07) * 0.03 + smoothWarp * 0.05;
        points.position.z = Math.sin(t * 0.1) * 1.1 + smoothProgress * 2.6;
        camera.fov = 62 + smoothProgress * 6 + Math.abs(smoothWarp) * 3;
        camera.updateProjectionMatrix();
        renderer.render(scene, camera);
        raf = requestAnimationFrame(frame);
      };

      const onVisibility = () => {
        if (reduced) return;
        cancelAnimationFrame(raf);
        if (!document.hidden) raf = requestAnimationFrame(frame);
      };
      document.addEventListener("visibilitychange", onVisibility);

      if (reduced) {
        points.rotation.z = 0.25;
        renderer.render(scene, camera);
      } else {
        raf = requestAnimationFrame(frame);
      }

      cleanup = () => {
        cancelAnimationFrame(raf);
        window.removeEventListener("resize", resize);
        observer?.disconnect();
        document.removeEventListener("visibilitychange", onVisibility);
        geometry.dispose();
        material.dispose();
        renderer.dispose();
      };
    })();

    return () => {
      disposed = true;
      cleanup?.();
    };
  }, [theme, fillContainer]);

  return (
    <canvas ref={canvasRef} className="tunnel-canvas" aria-hidden="true" />
  );
}
