import { useEffect, useRef, useState } from "react";
import { FileUp } from "lucide-react";
import type { JsonSchema, PlaygroundFileInput, Tool } from "../../model";
import { fileToBase64, fileToDataUri, isOpenAiFileParameter, normalizedSchema, schemaProperties, schemaType } from "../../lib/schema";
import { SelectControl } from "../../components/common";
import { Button } from "../../components/button";

const inputClass = "mt-2 h-10 w-full rounded-control border border-border bg-surface px-3 text-[13px] outline-none focus-visible:border-border-strong focus-visible:ring-2 focus-visible:ring-accent/30";

function StructuredValueInput({ id, value, type, onChange }: { id: string; value: unknown; type: string; onChange: (value: unknown) => void }) {
  const [draft, setDraft] = useState(value === undefined ? "" : JSON.stringify(value, null, 2));
  const [invalid, setInvalid] = useState(false);
  useEffect(() => { setDraft(value === undefined ? "" : JSON.stringify(value, null, 2)); setInvalid(false); }, [value]);
  const commit = () => {
    if (!draft.trim()) { onChange(undefined); setInvalid(false); return; }
    try { onChange(JSON.parse(draft)); setInvalid(false); }
    catch { setInvalid(true); }
  };
  const errorId = `${id}-error`;
  return <><textarea id={id} name={id} autoComplete="off" aria-invalid={invalid || undefined} aria-describedby={invalid ? errorId : undefined} className={`mt-2 min-h-28 w-full resize-y rounded-control border bg-surface px-3 py-2 font-mono text-[13px] outline-none focus-visible:ring-2 focus-visible:ring-accent/30 ${invalid ? "border-danger focus-visible:ring-danger/20" : "border-border focus-visible:border-border-strong"}`} value={draft} onChange={(event) => { setDraft(event.target.value); if (invalid) setInvalid(false); }} onBlur={commit} placeholder={type === "array" ? "[]" : "{}"} spellCheck={false} />{invalid && <span id={errorId} className="mt-1 block text-xs text-danger" role="alert">请输入有效的 JSON</span>}</>;
}

function FileArgumentInput({ id, adapter, value, onChange }: {
  id: string; adapter: PlaygroundFileInput; value: unknown; onChange: (value: unknown, filename?: string) => void;
}) {
  const [file, setFile] = useState<{ name: string; size: number; type: string }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (value !== undefined) return;
    setFile(undefined);
    if (inputRef.current) inputRef.current.value = "";
  }, [value]);

  const selectFile = async (selected?: File) => {
    if (!selected) return;
    if (adapter.maxSize !== undefined && selected.size > adapter.maxSize) {
      setError(`文件大小超过限制（最大 ${(adapter.maxSize / 1024 / 1024).toFixed(1)} MiB）`);
      return;
    }
    setBusy(true);
    setError("");
    try {
      onChange(adapter.encoding === "data-uri" ? await fileToDataUri(selected) : await fileToBase64(selected), selected.name);
      setFile({ name: selected.name, size: selected.size, type: selected.type });
    } catch (reason) {
      setFile(undefined);
      onChange(undefined);
      setError(reason instanceof Error ? reason.message : "文件读取失败");
    } finally {
      setBusy(false);
    }
  };
  const clear = () => {
    if (inputRef.current) inputRef.current.value = "";
    setFile(undefined);
    setError("");
    onChange(undefined);
  };
  const encoded = typeof value === "string" && value.length > 0;
  return <div>
    <input className={`${inputClass} h-auto p-2 file:mr-3 file:cursor-pointer file:rounded-ui file:border-0 file:bg-surface-muted file:px-3 file:py-2 file:text-ink disabled:opacity-65`} ref={inputRef} id={id} name={id} type="file" accept={adapter.accept?.join(",")} disabled={busy} onChange={(event) => void selectFile(event.target.files?.[0])} />
    <div className="mt-2 flex items-center gap-2 text-xs text-copy">
      <FileUp size={15} />
      <span className="min-w-0 flex-1 truncate">{busy ? "正在读取文件…" : file ? `${file.name} · ${(file.size / 1024).toFixed(1)} KB` : encoded ? "已设置 Base64 内容" : "选择文件后将编码为 Base64"}</span>
      {encoded && <Button variant="text" size="xs" onClick={clear}>清除</Button>}
    </div>
    <small className="mt-1 block text-xs text-muted">{adapter.encoding === "data-uri" ? "提交值为包含文件名和媒体类型的 Data URI" : "提交值为 Base64 字符串，不包含 data URL 前缀"}</small>
    {error && <span className="mt-1 block text-xs text-danger">{error}</span>}
  </div>;
}

function SchemaArgumentField({ name, source, required, value, fileInput, hostManagedFile, onChange }: {
  name: string; source: JsonSchema; required: boolean; value: unknown; fileInput?: PlaygroundFileInput;
  hostManagedFile: boolean; onChange: (value: unknown, filename?: string) => void;
}) {
  const schema = normalizedSchema(source);
  const type = schemaType(schema);
  const id = `argument-${name}`;
  const placeholder = schema.examples?.[0] ?? (required ? "必填" : "可选");
  let control: React.ReactNode;
  if (fileInput) {
    control = <FileArgumentInput id={id} adapter={fileInput} value={value} onChange={onChange} />;
  } else if (schema.enum?.length) {
    const options = [{ value: "unset", label: "请选择" }, ...schema.enum.map((item, index) => ({ value: `option-${index}`, label: typeof item === "string" ? item : JSON.stringify(item) }))];
    const selectedIndex = schema.enum.findIndex((item) => JSON.stringify(item) === JSON.stringify(value));
    control = <SelectControl id={id} className="mt-2" ariaLabel={`${schema.title ?? name}选项`} value={selectedIndex < 0 ? "unset" : `option-${selectedIndex}`} options={options} onChange={(next) => onChange(next === "unset" ? undefined : schema.enum?.[Number(next.slice(7))])} />;
  } else if (type === "boolean") {
    control = <SelectControl id={id} className="mt-2" ariaLabel={`${schema.title ?? name}布尔值`} value={value === undefined ? "unset" : value ? "true" : "false"} options={[{ value: "unset", label: "未设置" }, { value: "true", label: "是" }, { value: "false", label: "否" }]} onChange={(next) => onChange(next === "unset" ? undefined : next === "true")} />;
  } else if (type === "number" || type === "integer") {
    control = <input className={inputClass} id={id} name={id} autoComplete="off" required={required} inputMode={type === "integer" ? "numeric" : "decimal"} type="number" value={typeof value === "number" ? value : ""} min={schema.minimum} max={schema.maximum} step={type === "integer" ? 1 : "any"} placeholder={String(placeholder)} onChange={(event) => onChange(event.target.value === "" ? undefined : Number(event.target.value))} />;
  } else if (type === "array" || type === "object") {
    control = <StructuredValueInput id={id} value={value} type={type} onChange={onChange} />;
  } else {
    control = <input className={inputClass} id={id} name={id} autoComplete="off" required={required} type={schema.format === "password" ? "password" : "text"} value={typeof value === "string" ? value : ""} placeholder={String(placeholder)} onChange={(event) => onChange(event.target.value || undefined)} />;
  }
  return <div className="min-w-0">
    <label className="flex flex-wrap items-center gap-2 text-[13px] font-medium" htmlFor={id}><span className="break-all">{schema.title ?? name}</span>{required && <em className="px-1 text-xs not-italic text-danger">必填</em>}{schema.title && schema.title !== name && <code className="ml-auto break-all font-mono text-xs font-normal text-muted">{name}</code>}</label>
    {schema.description && <p className="mb-2 mt-1 text-xs text-copy">{schema.description}</p>}
    {control}
    {hostManagedFile && !fileInput && <small className="mt-1 block text-xs text-muted">该参数声明了 openai/fileParams，需要兼容的 OpenAI Host 填充；Platform 未擅自转换文件内容。</small>}
  </div>;
}

export function SchemaArgumentsForm({ tool, fileInputs, value, onChange }: {
  tool?: Tool; fileInputs?: Record<string, PlaygroundFileInput>; value: Record<string, unknown>;
  onChange: (value: Record<string, unknown>) => void;
}) {
  const { properties, required } = schemaProperties(tool);
  return <div className="space-y-5">{Object.entries(properties).map(([name, schema]) => <SchemaArgumentField key={name} name={name} source={schema} required={required.has(name)} value={value[name]} fileInput={fileInputs?.[name]} hostManagedFile={isOpenAiFileParameter(tool, name)} onChange={(nextValue, filename) => {
    const next = { ...value };
    if (nextValue === undefined) delete next[name]; else next[name] = nextValue;
    const filenameArgument = fileInputs?.[name]?.filenameArgument;
    if (filename && filenameArgument) next[filenameArgument] = filename;
    onChange(next);
  }} />)}</div>;
}
