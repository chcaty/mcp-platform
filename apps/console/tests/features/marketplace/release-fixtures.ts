import type { MarketEntry, MarketRelease, MarketReleaseCandidate, MarketReleaseList, MarketReleaseQuality } from "../../../src/model";
import { marketEntry } from "./fixtures";

export const releaseCommit = "a".repeat(40);
export const releaseDigest = `sha256:${"b".repeat(64)}`;

export function releaseEntry(overrides: Partial<MarketEntry> = {}): MarketEntry {
  return marketEntry({ observedState: "connected", deploymentCount: 1, serviceIds: ["invoice"],
    instances: [{ id: "invoice-production", state: "healthy", commit: releaseCommit, imageDigest: releaseDigest, serviceIds: ["invoice"] }], ...overrides });
}

export function releaseQuality(status: MarketReleaseQuality["status"] = "warning"): MarketReleaseQuality {
  return { status, checkedAt: "2026-10-29T08:00:00Z", kind: "native-read-only", coverage: "仅执行原生只读检查，不代表完整协议认证。", checks: [
    { id: "artifact", label: "产物与固定构建记录一致", status: "pass" },
    { id: "service", label: status === "passed" ? "服务连接检查通过" : "服务检查需要处理", status: status === "passed" ? "pass" : status === "warning" ? "warning" : status === "failed" ? "fail" : "info", serverId: "invoice" },
  ] };
}

export function releaseCandidate(overrides: Partial<MarketReleaseCandidate> = {}): MarketReleaseCandidate {
  return { deploymentId: "invoice-production", commit: releaseCommit, digest: releaseDigest, buildId: "fixed-build", imageRepository: "registry.test/invoice", fingerprint: "checked-warning-v1", quality: releaseQuality(), ...overrides };
}

export function publishedRelease(overrides: Partial<MarketRelease> = {}): MarketRelease {
  return { id: "release-1", entryId: "repository:finance:invoice", repoId: "finance", mcpId: "invoice", version: "1.0.0", status: "published", revision: 1,
    publishedAt: "2026-10-29T08:00:00Z", commit: releaseCommit, imageRepository: "registry.test/invoice", tag: "fixed-build-tag", digest: releaseDigest, buildId: "fixed-build", deploymentId: "invoice-production", quality: releaseQuality(),
    metadata: { description: "Frozen release information", maintainer: "Release maintainer" }, ...overrides };
}

export function releaseList(items: MarketRelease[] = [], overrides: Partial<MarketReleaseList> = {}): MarketReleaseList {
  return { items, total: items.length, offset: 0, limit: 24, ...overrides };
}
