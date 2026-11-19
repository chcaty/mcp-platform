import { useEffect, useState } from "react";
import { Download } from "lucide-react";
import { buttonClass } from "../../components/button";
import { InlineNotice } from "../../components/inline-notice";
import type { SkillFileContent } from "../../model";
import { skillFileBlob, skillFileKind } from "./skill-file-format";

export function SkillAttachmentViewer({ file }: { file: SkillFileContent }) {
  const [source, setSource] = useState<{ file: SkillFileContent; url: string }>();
  const [failed, setFailed] = useState<SkillFileContent>();
  useEffect(() => {
    const url = URL.createObjectURL(skillFileBlob(file));
    setSource({ file, url });
    return () => URL.revokeObjectURL(url);
  }, [file]);
  const url = source?.file === file ? source.url : undefined;
  const kind = skillFileKind(file.path, file.mediaType);
  return <div className="min-w-0 space-y-3">
    {url && <div className="flex justify-end"><a className={buttonClass({ size: "sm" })} href={url} download={file.path.split("/").pop()}><Download aria-hidden="true" size={14} />下载文件</a></div>}
    {failed === file && <InlineNotice tone="warning">浏览器无法预览此文件，可以下载后打开。</InlineNotice>}
    {url && (kind === "image" ? <img className="max-w-full rounded-ui" src={url} alt={file.path} onError={() => setFailed(file)} />
      : kind === "pdf" ? <object className="h-[75vh] min-h-96 w-full" data={url} type="application/pdf"><p className="text-sm text-muted">浏览器未启用 PDF 预览，请下载后打开。</p></object>
        : kind === "audio" ? <audio className="w-full" src={url} controls preload="metadata" onError={() => setFailed(file)} />
          : kind === "video" ? <video className="max-h-[75vh] w-full" src={url} controls preload="metadata" onError={() => setFailed(file)} />
            : <p className="text-sm text-muted">此文件格式暂不支持内嵌预览，可以下载后打开。</p>)}
  </div>;
}
