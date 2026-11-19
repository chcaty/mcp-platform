import { useCallback, useEffect, useRef } from "react";
import type { McpUiDisplayMode } from "@modelcontextprotocol/ext-apps/app-bridge";

/** Keep the iframe mounted; native fullscreen falls back to the window overlay. */
export function useAppFullscreen(mode: McpUiDisplayMode, setMode: (mode: McpUiDisplayMode) => void) {
  const current = useRef(mode);
  current.current = mode;
  const mounted = useRef(false);
  const ownsNative = useRef(false);
  const exitNative = useCallback(() => {
    if (ownsNative.current && document.fullscreenElement === document.documentElement) {
      ownsNative.current = false;
      void document.exitFullscreen().catch(() => {});
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    const changed = () => {
      if (ownsNative.current && !document.fullscreenElement) {
        ownsNative.current = false;
        setMode("inline");
      }
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented && !document.fullscreenElement && current.current === "fullscreen") setMode("inline");
    };
    document.addEventListener("fullscreenchange", changed);
    document.addEventListener("keydown", escape);
    return () => {
      mounted.current = false;
      document.removeEventListener("fullscreenchange", changed);
      document.removeEventListener("keydown", escape);
      exitNative();
    };
  }, [exitNative, setMode]);

  useEffect(() => {
    if (mode !== "fullscreen") { exitNative(); return; }
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => { document.body.style.overflow = previous; };
  }, [mode, exitNative]);

  return useCallback(() => {
    if (current.current === "fullscreen") {
      current.current = "inline";
      setMode("inline");
      exitNative();
      return;
    }
    current.current = "fullscreen";
    setMode("fullscreen");
    if (!document.fullscreenElement && !ownsNative.current && document.documentElement.requestFullscreen) {
      ownsNative.current = true;
      void document.documentElement.requestFullscreen().then(() => {
        if (!mounted.current || current.current !== "fullscreen") exitNative();
      }).catch(() => { ownsNative.current = false; });
    }
  }, [exitNative, setMode]);
}
