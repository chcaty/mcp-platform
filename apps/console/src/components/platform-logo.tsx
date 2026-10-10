export function PlatformLogo({ className = "size-10" }: { className?: string }) {
  return <img className={`${className} flex-none`} src="/platform-logo.svg" width="40" height="40" alt="" aria-hidden="true" />;
}
