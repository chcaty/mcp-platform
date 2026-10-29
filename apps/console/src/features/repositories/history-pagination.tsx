export function HistoryPagination({ label, page, count, pageSize, busy, onPage }: {
  label: string;
  page: number;
  count: number;
  pageSize: number;
  busy: boolean;
  onPage: (page: number) => void;
}) {
  if (page === 0 && count < pageSize) return null;
  return <nav aria-label={`${label}分页`} className="my-4 flex flex-wrap items-center justify-end gap-2 text-xs text-copy">
    <span>第 {page + 1} 页 · 本页 {count} 条</span>
    <button className="secondary-button compact" disabled={busy || page === 0} onClick={() => onPage(page - 1)}>上一页</button>
    {page * pageSize >= 10_000 && <span>已到历史浏览上限（起始偏移 10000）</span>}
    <button className="secondary-button compact" disabled={busy || count < pageSize || page * pageSize >= 10_000} onClick={() => onPage(page + 1)}>下一页</button>
  </nav>;
}
