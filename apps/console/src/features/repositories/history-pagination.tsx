import { Pagination } from "../../components/pagination";
export function HistoryPagination({ label, page, count, pageSize, busy, onPage }: {
  label: string;
  page: number;
  count: number;
  pageSize: number;
  busy: boolean;
  onPage: (page: number) => void;
}) {
  if (page === 0 && count < pageSize) return null;
  return <Pagination className="my-4 justify-end text-copy" label={`${label}分页`}
    summary={<><span>第 {page + 1} 页 · 本页 {count} 条</span>{page * pageSize >= 10_000 && <span>已到历史浏览上限（起始偏移 10000）</span>}</>}
    previousDisabled={busy || page === 0} nextDisabled={busy || count < pageSize || page * pageSize >= 10_000}
    onPrevious={() => onPage(page - 1)} onNext={() => onPage(page + 1)} />;
}
