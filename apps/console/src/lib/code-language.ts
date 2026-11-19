import type { Extension } from "@codemirror/state";
import { StreamLanguage } from "@codemirror/language";
import { python } from "@codemirror/lang-python";
import { javascript } from "@codemirror/lang-javascript";
import { html } from "@codemirror/lang-html";
import { json } from "@codemirror/lang-json";
import { css } from "@codemirror/lang-css";
import { go } from "@codemirror/legacy-modes/mode/go";
import { shell } from "@codemirror/legacy-modes/mode/shell";
import { yaml } from "@codemirror/legacy-modes/mode/yaml";
import { toml } from "@codemirror/legacy-modes/mode/toml";

export function codeLanguage(filename: string): Extension[] {
  const extension = filename.toLowerCase().split(".").pop();
  switch (extension) {
    case "py": case "pyi": return [python()];
    case "js": case "mjs": case "cjs": case "jsx": return [javascript({ jsx: extension === "jsx" })];
    case "ts": case "tsx": return [javascript({ typescript: true, jsx: extension === "tsx" })];
    case "html": case "htm": return [html()];
    case "json": return [json()];
    case "css": return [css()];
    case "go": return [StreamLanguage.define(go)];
    case "sh": case "bash": case "zsh": return [StreamLanguage.define(shell)];
    case "yaml": case "yml": return [StreamLanguage.define(yaml)];
    case "toml": return [StreamLanguage.define(toml)];
    default: return [];
  }
}
