import { createContext, useCallback, useContext, useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react";
import { CheckCircle2, Info, X, XCircle } from "lucide-react";
import { Button } from "./button";
import { cx } from "./common";

type ToastMessage = { tone?: "success" | "danger" | "neutral"; title: ReactNode; description?: ReactNode };
type ToastEntry = ToastMessage & { id: number };
const ToastContext = createContext<(message: ToastMessage) => void>(() => undefined);
export const useToast = () => useContext(ToastContext);

/** Cross-page operation feedback; field validation and recoverable errors stay in their forms. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [entries, setEntries] = useState<ToastEntry[]>([]);
  const nextId = useRef(0);
  const dismiss = useCallback((id: number) => setEntries((items) => items.filter((entry) => entry.id !== id)), []);
  const show = useCallback((message: ToastMessage) => {
    const id = ++nextId.current;
    setEntries((items) => [...items.slice(-3), { ...message, id }]);
  }, []);
  return <ToastContext.Provider value={show}>
    {children}
    <div className="pointer-events-none fixed bottom-4 right-4 z-[var(--ui-z-toast)] flex w-[min(380px,calc(100vw-32px))] flex-col gap-2 max-sm:left-4 max-sm:right-auto">
      {entries.map((entry) => <ToastCard key={entry.id} entry={entry} onDismiss={() => dismiss(entry.id)} />)}
    </div>
  </ToastContext.Provider>;
}

function ToastCard({ entry, onDismiss }: { entry: ToastEntry; onDismiss: () => void }) {
  const tone = entry.tone ?? "neutral";
  const dismissLater = useEffectEvent(onDismiss);
  useEffect(() => {
    if (tone === "danger") return;
    const timer = window.setTimeout(dismissLater, 4_000);
    return () => window.clearTimeout(timer);
  }, [tone]);
  const Icon = tone === "success" ? CheckCircle2 : tone === "danger" ? XCircle : Info;
  return <div role={tone === "danger" ? "alert" : "status"}
    className="pointer-events-auto flex items-start gap-3 rounded-overlay border border-border bg-[var(--ui-surface-overlay)] p-3 shadow-float">
    <Icon aria-hidden="true" size={16} className={cx("mt-0.5 flex-none", tone === "danger" ? "text-danger" : tone === "success" ? "text-success" : "text-copy")} />
    <div className="min-w-0 flex-1 text-[13px]"><p className="break-words font-medium text-ink">{entry.title}</p>
      {entry.description && <p className="mt-0.5 break-words text-xs text-copy">{entry.description}</p>}</div>
    <Button variant="icon" size="sm" className="size-6 flex-none border-0 bg-transparent" onClick={onDismiss} aria-label="关闭通知"><X aria-hidden="true" size={14} /></Button>
  </div>;
}
