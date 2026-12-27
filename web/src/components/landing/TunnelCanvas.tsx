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
export function TunnelCanvas() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const theme = useUiStore((state) => state.theme);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    let disposed = false;
    let cleanup: (() => void) | undefined;

    void (async () => {
      const THREE = await import("three");
      if (disposed) return;

      const reduced = window.matchMedia(
        "(prefers-reduced-motion: reduce)",
      ).matches;
      const small = window.innerWidth < 640;
      const renderer = new THREE.WebGLRenderer({
        canvas,
        alpha: true,
        antialias: false,
      });
      renderer.setPixelRatio(
        Math.min(window.devicePixelRatio, small ? 1.25 : 1.5),
      );
      const scene = new THREE.Scene();
      const camera = new THREE.PerspectiveCamera(62, 1, 0.1, 120);
      camera.position.z = 14;

      const count = small ? 1400 : 3400;
      const positions = new Float32Array(count * 3);
      const colors = new Float32Array(count * 3);
      const palette =
        theme === "dark"
          ? ["#c8102e", "#ff4d6d", "#f4a0b0", "#edeae6", "#7a061c"]
          : ["#c8102e", "#e0455f", "#d98a97", "#7a061c", "#a50d26"];
      const color = new THREE.Color();
      for (let i = 0; i < count; i++) {
        const angle = Math.random() * Math.PI * 2;
        const radius = 4.2 + Math.pow(Math.random(), 0.7) * 8;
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
        size: small ? 0.1 : 0.09,
        vertexColors: true,
        transparent: true,
        opacity: theme === "dark" ? 0.85 : 0.55,
        depthWrite: false,
        blending:
          theme === "dark" ? THREE.AdditiveBlending : THREE.NormalBlending,
      });
      const points = new THREE.Points(geometry, material);
      scene.add(points);

      const resize = () => {
        renderer.setSize(window.innerWidth, window.innerHeight, false);
        camera.aspect = window.innerWidth / window.innerHeight;
        camera.updateProjectionMatrix();
      };
      resize();
      window.addEventListener("resize", resize);

      let raf = 0;
      let lastScroll = window.scrollY;
      let velocity = 0;
      const start = performance.now();
      const frame = (now: number) => {
        if (disposed) return;
        const t = (now - start) / 1000;
        const max = Math.max(
          1,
          document.documentElement.scrollHeight - window.innerHeight,
        );
        const progress = Math.min(1, window.scrollY / max);
        velocity += (window.scrollY - lastScroll - velocity) * 0.08;
        lastScroll = window.scrollY;
        const warp = Math.max(-1, Math.min(1, velocity / 60));
        points.rotation.z = t * 0.02 + progress * 1.6;
        points.rotation.x = Math.sin(t * 0.12) * 0.06 + warp * 0.12;
        points.position.z = Math.sin(t * 0.18) * 2.2 + progress * 6;
        camera.fov = 62 + progress * 16 + Math.abs(warp) * 8;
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
        points.rotation.z = 0.4;
        renderer.render(scene, camera);
      } else {
        raf = requestAnimationFrame(frame);
      }

      cleanup = () => {
        cancelAnimationFrame(raf);
        window.removeEventListener("resize", resize);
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
  }, [theme]);

  return (
    <canvas ref={canvasRef} className="tunnel-canvas" aria-hidden="true" />
  );
}
