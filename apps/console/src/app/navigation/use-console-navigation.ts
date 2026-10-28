import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useReducer, useRef } from "react";
import type { PlatformMode } from "../../model";
import { formatConsoleLocation, parseConsoleLocation, shouldReplaceHistory, type ConsoleLocation, type ConsoleSection, type ServiceTab } from "./console-location";

type Options = {
  section: ConsoleSection;
  setSection: (section: ConsoleSection) => void;
  serviceId?: string;
  setServiceId: (id?: string) => void;
  serviceTab?: ServiceTab;
  requestServiceTab: (tab: ServiceTab, id: string) => void;
  repoId?: string;
  setRepoId: (id?: string) => void;
  platformMode?: PlatformMode;
  isAdmin: boolean;
  stopApp: () => Promise<void>;
  refreshServices: () => Promise<void>;
  onNavigated: () => void;
  onError: (message: string) => void;
};

/** Keep service/App ownership changes ordered, including asynchronous Back/Forward replay. */
export function useConsoleNavigation(options: Options) {
  const { section, serviceId, serviceTab, repoId, platformMode, isAdmin, setSection } = options;
  const ticket = useRef(0);
  const pendingReplay = useRef(false);
  const access = useRef({ isAdmin, platformMode });
  const visible = useRef({ section, serviceId, tab: serviceTab, repoId });
  useLayoutEffect(() => { access.current = { isAdmin, platformMode }; }, [isAdmin, platformMode]);
  useLayoutEffect(() => { visible.current = { section, serviceId, tab: serviceTab, repoId }; }, [section, serviceId, serviceTab, repoId]);
  const [revision, settled] = useReducer((value: number) => value + 1, 0);
  const navigate = useCallback(async (next: ConsoleLocation, replay = false) => {
    const current = ++ticket.current;
    if (replay) pendingReplay.current = true;
    try {
      await options.stopApp();
      if (current !== ticket.current) return;
      pendingReplay.current = false;
      const denied = !access.current.isAdmin && ["publications", "observability", "settings"].includes(next.section);
      const unavailable = next.section === "repositories" && access.current.platformMode?.capabilities.repositories === false;
      if (denied || unavailable) {
        next = { section: "servers", serviceId };
        window.history.replaceState(window.history.state, "", `${window.location.pathname}${formatConsoleLocation(next)}${window.location.hash}`);
      }
      options.setSection(next.section);
      if (next.section === "servers") {
        options.setServiceId(next.serviceId);
        if (next.serviceId && next.tab) options.requestServiceTab(next.tab, next.serviceId);
        if (section !== "servers") void options.refreshServices();
      }
      if (next.section === "repositories") options.setRepoId(next.repoId);
      options.onNavigated();
      settled();
    } catch (reason) {
      if (current !== ticket.current) return;
      pendingReplay.current = false;
      // Restore the visible workspace if an App refuses to finish shutdown.
      const search = formatConsoleLocation(visible.current);
      window.history.replaceState(window.history.state, "", `${window.location.pathname}${search}${window.location.hash}`);
      options.onError(reason instanceof Error ? reason.message : String(reason));
      settled();
    }
  }, [section, serviceId, serviceTab, repoId, options.stopApp, options.setSection, options.setServiceId,
    options.requestServiceTab, options.refreshServices, options.setRepoId, options.onNavigated, options.onError]);

  const search = formatConsoleLocation({ section, serviceId, tab: serviceTab, repoId });
  useEffect(() => {
    if (pendingReplay.current) return;
    if (search === window.location.search) return;
    const url = `${window.location.pathname}${search}${window.location.hash}`;
    const previous = parseConsoleLocation(window.location.search);
    const inaccessible = !isAdmin && ["publications", "observability", "settings"].includes(previous.section)
      || previous.section === "repositories" && platformMode?.capabilities.repositories === false;
    if (inaccessible || shouldReplaceHistory(previous, parseConsoleLocation(search))) {
      window.history.replaceState(window.history.state, "", url);
    } else {
      window.history.pushState(null, "", url);
    }
  }, [search, revision, isAdmin, platformMode?.capabilities.repositories]);

  const replay = useEffectEvent(() => { void navigate(parseConsoleLocation(window.location.search), true); });
  useEffect(() => {
    window.addEventListener("popstate", replay);
    return () => { ticket.current++; window.removeEventListener("popstate", replay); };
  }, []);

  useEffect(() => {
    const denied = !isAdmin && ["publications", "observability", "settings"].includes(section);
    if (!denied && !(platformMode && !platformMode.capabilities.repositories && section === "repositories")) return;
    ticket.current++;
    pendingReplay.current = false;
    const search = formatConsoleLocation({ section: "servers", serviceId });
    window.history.replaceState(window.history.state, "", `${window.location.pathname}${search}${window.location.hash}`);
    setSection("servers");
  }, [isAdmin, platformMode, section, serviceId, setSection]);

  const selectSection = useCallback((next: ConsoleSection) => navigate({ section: next, serviceId, repoId, tab: serviceTab }), [navigate, serviceId, repoId, serviceTab]);
  const selectService = useCallback((id: string) => navigate({ section: "servers", serviceId: id }), [navigate]);
  const selectRepository = useCallback((id: string) => navigate({ section: "repositories", repoId: id }), [navigate]);
  return { selectSection, selectService, selectRepository };
}
