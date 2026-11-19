import { useMemo, useRef, useState } from "react";
import CodeMirror, { type ReactCodeMirrorRef } from "@uiw/react-codemirror";
import { EditorView } from "@codemirror/view";
import { EditorState } from "@codemirror/state";
import { openSearchPanel, search } from "@codemirror/search";
import { Copy, Search, WrapText } from "lucide-react";
import { Button } from "./button";
import { useCopyFeedback } from "../lib/use-copy-feedback";
import { codeLanguage } from "../lib/code-language";

const theme = EditorView.theme({
  "&": { fontSize: "12px", color: "var(--ui-text-primary)", backgroundColor: "var(--ui-surface-1)" },
  ".cm-scroller": { fontFamily: "var(--ui-font-mono)", lineHeight: "1.8", overflow: "auto", scrollbarWidth: "none" },
  ".cm-scroller::-webkit-scrollbar": { display: "none" },
  ".cm-content": { padding: "12px 0" },
  ".cm-gutters": { backgroundColor: "var(--ui-surface-2)", color: "var(--ui-text-muted)", borderColor: "var(--ui-border-default)" },
  ".cm-panels": { backgroundColor: "var(--ui-surface-2)", color: "var(--ui-text-primary)" },
  ".cm-search": { display: "flex", flexWrap: "wrap", gap: "6px", padding: "8px" },
  ".cm-textfield": { minWidth: "0", maxWidth: "100%", background: "var(--ui-surface-1)", border: "1px solid var(--ui-border-default)", borderRadius: "6px" },
  ".cm-button": { background: "var(--ui-surface-1)", border: "1px solid var(--ui-border-default)", borderRadius: "6px" },
});
const phrases = EditorState.phrases.of({ Find: "查找", next: "下一处", previous: "上一处", all: "全部", "match case": "区分大小写", regexp: "正则", "by word": "全词", close: "关闭", "Fold line": "折叠行", "Unfold line": "展开行" });

/** Virtualized, read-only source viewer, loaded only when source is requested. */
export default function CodeViewer({ text, filename, scope = filename }: { text: string; filename: string; scope?: string }) {
  const editor = useRef<ReactCodeMirrorRef>(null);
  const [wrap, setWrap] = useState(false);
  const { state, copy } = useCopyFeedback(scope);
  const extensions = useMemo(() => [theme, phrases, search({ top: true }), ...codeLanguage(filename),
    EditorView.contentAttributes.of({ "aria-label": `${filename} 源码`, tabindex: "0" }),
    ...(wrap ? [EditorView.lineWrapping] : []),
  ], [filename, wrap]);
  const lines = useMemo(() => text.split("\n").length, [text]);
  return <div className="min-w-0 overflow-hidden rounded-ui border border-border">
    <div className="flex flex-wrap items-center gap-2 border-b border-border bg-surface-subtle p-2">
      <span className="min-w-0 flex-1 truncate text-xs text-muted" title={filename}>{filename} · {lines} 行</span>
      <Button size="xs" onClick={() => { if (editor.current?.view) openSearchPanel(editor.current.view); }}><Search aria-hidden="true" size={13} />查找</Button>
      <Button size="xs" aria-pressed={wrap} onClick={() => setWrap(!wrap)}><WrapText aria-hidden="true" size={13} />自动换行</Button>
      <Button size="xs" onClick={() => void copy(text)}><Copy aria-hidden="true" size={13} />{state === "copied" ? "已复制" : "复制源码"}</Button>
      <span role="status" className="text-xs text-muted">{state === "failed" ? "复制失败，请选中源码复制" : state === "copied" ? "已复制到剪贴板" : ""}</span>
    </div>
    <CodeMirror ref={editor} value={text} readOnly editable={false} indentWithTab={false} minHeight="240px"
      theme="light" extensions={extensions} basicSetup={{ lineNumbers: true, foldGutter: true, highlightActiveLine: false, highlightActiveLineGutter: false, autocompletion: false, bracketMatching: false }} />
  </div>;
}
