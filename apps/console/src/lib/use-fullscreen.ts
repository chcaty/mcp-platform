import { useCallback, useEffect, useRef } from "react";

/** Keep the iframe mounted; native fullscreen falls back to the window overlay. */
export function useFullscreen(fullscreen: boolean, setFullscreen: (fullscreen: boolean) => void) {
  const current = useRef(fullscreen);
  current.current = fullscreen;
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
        setFullscreen(false);
      }
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented && !document.fullscreenElement && current.current) setFullscreen(false);
    };
    document.addEventListener("fullscreenchange", changed);
    document.addEventListener("keydown", escape);
    return () => {
      mounted.current = false;
      document.removeEventListener("fullscreenchange", changed);
      document.removeEventListener("keydown", escape);
      exitNative();
    };
  }, [exitNative, setFullscreen]);

  useEffect(() => {
    if (!fullscreen) { exitNative(); return; }
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => { document.body.style.overflow = previous; };
  }, [fullscreen, exitNative]);

  return useCallback(() => {
    if (current.current) {
      current.current = false;
      setFullscreen(false);
      exitNative();
      return;
    }
    current.current = true;
    setFullscreen(true);
    if (!document.fullscreenElement && !ownsNative.current && document.documentElement.requestFullscreen) {
      ownsNative.current = true;
      void document.documentElement.requestFullscreen().then(() => {
        if (!mounted.current || !current.current) exitNative();
      }).catch(() => { ownsNative.current = false; });
    }
  }, [exitNative, setFullscreen]);
}
