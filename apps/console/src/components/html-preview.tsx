/** Static file preview. Scripts, forms and parent-window access stay disabled. */
export function HtmlPreview({ html, title }: { html: string; title: string }) {
  return <div className="bg-white"><iframe className="block h-[520px] w-full border-0 bg-white" sandbox="" srcDoc={html} title={`${title} 安全预览`} /></div>;
}
