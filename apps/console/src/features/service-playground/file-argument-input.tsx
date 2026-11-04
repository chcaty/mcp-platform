import { useEffect, useMemo, useRef, useState } from "react";
import { FileUp } from "lucide-react";
import type { PlaygroundFileInput } from "../../model";
import { Button } from "../../components/button";
import { fileToBase64, fileToDataUri } from "../../lib/schema";
import { createSelectionRequests } from "../../lib/selection-requests";

/** A file read belongs to this field and its current controlled value. */
export function FileArgumentInput({ id, adapter, value, onChange }: {
  id: string; adapter: PlaygroundFileInput; value: unknown; onChange: (value: unknown, filename?: string) => void;
}) {
  const [file, setFile] = useState<{ name: string; size: number }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const requests = useMemo(createSelectionRequests, []);
  const currentValue = useRef(value);
  currentValue.current = value;
  const change = useRef(onChange);
  change.current = onChange;
  const emittedValue = useRef<unknown>(undefined);

  useEffect(() => {
    requests.invalidate();
    setBusy(false);
    if (value !== emittedValue.current) {
      setError("");
      setFile(undefined);
      if (inputRef.current) inputRef.current.value = "";
    }
    return () => requests.invalidate();
  }, [value, requests]);

  const selectFile = async (selected?: File) => {
    if (!selected) return;
    const current = requests.begin();
    // File metadata is rendered below; release the native value so choosing the
    // same filename again still fires change, including after a failed read.
    if (inputRef.current) inputRef.current.value = "";
    setBusy(false);
    if (adapter.maxSize !== undefined && selected.size > adapter.maxSize) {
      setError(`文件大小超过限制（最大 ${(adapter.maxSize / 1024 / 1024).toFixed(1)} MiB）`);
      return;
    }
    setBusy(true);
    setError("");
    try {
      const encoded = adapter.encoding === "data-uri" ? await fileToDataUri(selected) : await fileToBase64(selected);
      if (!current() || currentValue.current !== value) return;
      emittedValue.current = encoded;
      change.current(encoded, selected.name);
      setFile({ name: selected.name, size: selected.size });
    } catch (reason) {
      if (!current() || currentValue.current !== value) return;
      setFile(undefined);
      emittedValue.current = undefined;
      change.current(undefined);
      setError(reason instanceof Error ? reason.message : "文件读取失败");
    } finally {
      if (current()) setBusy(false);
    }
  };
  const clear = () => {
    requests.invalidate();
    if (inputRef.current) inputRef.current.value = "";
    setBusy(false); setFile(undefined); setError("");
    emittedValue.current = undefined;
    onChange(undefined);
  };
  const encoded = typeof value === "string" && value.length > 0;
  const errorId = `${id}-error`;
  return <div>
    <input className="mt-2 h-auto w-full rounded-control border border-border bg-surface p-2 text-[13px] file:mr-3 file:cursor-pointer file:rounded-ui file:border-0 file:bg-surface-muted file:px-3 file:py-2 file:text-ink disabled:opacity-65" ref={inputRef} id={id} name={id} type="file" accept={adapter.accept?.join(",")} disabled={busy} aria-invalid={Boolean(error) || undefined} aria-describedby={error ? errorId : undefined} onChange={(event) => void selectFile(event.target.files?.[0])} />
    <div className="mt-2 flex items-center gap-2 text-xs text-copy">
      <FileUp size={15} />
      <span className="min-w-0 flex-1 truncate">{busy ? "正在读取文件…" : file ? `${file.name} · ${(file.size / 1024).toFixed(1)} KB` : encoded ? "已设置 Base64 内容" : "选择文件后将编码为 Base64"}</span>
      {(encoded || busy) && <Button variant="text" size="xs" onClick={clear}>清除</Button>}
    </div>
    <small className="mt-1 block text-xs text-muted">{adapter.encoding === "data-uri" ? "提交值为包含文件名和媒体类型的 Data URI" : "提交值为 Base64 字符串，不包含 data URL 前缀"}</small>
    {error && <span id={errorId} role="alert" className="mt-1 block text-xs text-danger">{error}</span>}
  </div>;
}
