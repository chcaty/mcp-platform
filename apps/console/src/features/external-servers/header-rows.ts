const SECRET_PREFIX = "secret:";

export type HeaderRow = { name: string; value: string; secret: boolean };

export function parseHeaderRows(headers?: Record<string, string>): HeaderRow[] {
  return Object.entries(headers ?? {}).map(([name, value]) => ({
    name,
    value: value.startsWith(SECRET_PREFIX) ? value.slice(SECRET_PREFIX.length) : value,
    secret: value.startsWith(SECRET_PREFIX),
  }));
}

export function serializeHeaderRows(rows: HeaderRow[]): Record<string, string> | undefined {
  const headers: Record<string, string> = {};
  for (const row of rows) {
    const name = row.name.trim();
    const value = row.value.trim();
    if (!name || !value) continue;
    headers[name] = row.secret ? `${SECRET_PREFIX}${value}` : value;
  }
  return Object.keys(headers).length ? headers : undefined;
}

export function headerRowsError(rows: HeaderRow[]): string | undefined {
  const names = new Set<string>();
  for (const row of rows) {
    const name = row.name.trim();
    if (!name || !row.value.trim()) return "请求头名称和值都不能为空；请补全或删除该行。";
    if (!/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(name)) return `请求头 ${name} 的名称无效。`;
    if (/[\r\n]/.test(row.value)) return `请求头 ${name} 的值不能包含换行。`;
    const normalized = name.toLowerCase();
    if (names.has(normalized)) return `请求头 ${name} 重复，请只保留一行。`;
    names.add(normalized);
  }
  return undefined;
}
