import { useEffect, useRef, useState } from "react";
import type { JsonSchema, PlaygroundFileInput, Tool } from "../../model";
import { isOpenAiFileParameter, normalizedSchema, schemaProperties, schemaType } from "../../lib/schema";
import { SelectControl } from "../../components/select-control";
import { FileArgumentInput } from "./file-argument-input";

const inputClass = "form-field__control mt-2";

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
  return <><textarea id={id} name={id} autoComplete="off" aria-invalid={invalid || undefined} aria-describedby={invalid ? errorId : undefined} className="form-field__control mt-2 min-h-28 resize-y font-mono text-[13px]" value={draft} onChange={(event) => { setDraft(event.target.value); if (invalid) setInvalid(false); }} onBlur={commit} placeholder={type === "array" ? "[]" : "{}"} spellCheck={false} />{invalid && <span id={errorId} className="mt-1 block text-xs text-danger" role="alert">请输入有效的 JSON</span>}</>;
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
  const signature = JSON.stringify([tool?.name, tool?.inputSchema, fileInputs]);
  const scope = useRef({ signature, version: 0 });
  if (scope.current.signature !== signature) scope.current = { signature, version: scope.current.version + 1 };
  return <div className="space-y-5">{Object.entries(properties).map(([name, schema]) => <SchemaArgumentField key={`${scope.current.version}:${name}`} name={name} source={schema} required={required.has(name)} value={value[name]} fileInput={fileInputs?.[name]} hostManagedFile={isOpenAiFileParameter(tool, name)} onChange={(nextValue, filename) => {
    const next = { ...value };
    if (nextValue === undefined) delete next[name]; else next[name] = nextValue;
    const filenameArgument = fileInputs?.[name]?.filenameArgument;
    if (filenameArgument) {
      if (filename) next[filenameArgument] = filename;
      else if (nextValue === undefined) delete next[filenameArgument];
    }
    onChange(next);
  }} />)}</div>;
}
