import { TriangleAlert } from "lucide-react";
import { FormDialog } from "./form-dialog";
import { Button } from "./button";

export function ConfirmDialog({ open, title, description, confirmLabel = "确认", busy = false, onClose, onConfirm }: {
  open: boolean;
  title: string;
  description: string;
  confirmLabel?: string;
  busy?: boolean;
  onClose: () => void;
  onConfirm: () => void;
}) {
  return <FormDialog
    open={open}
    onClose={() => { if (!busy) onClose(); }}
    icon={TriangleAlert}
    title={title}
    description={description}
    closeLabel="关闭确认弹窗"
    panelClassName="max-w-[440px]"
    bodyClassName="hidden"
    footer={<>
      <Button onClick={onClose} disabled={busy}>取消</Button>
      <Button variant="primary" tone="danger" onClick={onConfirm} disabled={busy}>{busy ? "处理中…" : confirmLabel}</Button>
    </>}
  ><span /></FormDialog>;
}
