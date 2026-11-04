import type { StatePillTone } from "../../components/state-pill";

export const PHASE_LABELS: Record<string, string> = {
  queued: "排队中",
  building: "构建中",
  pushing: "推送中",
  done: "完成",
  failed: "失败",
  canceled: "已取消",
  canceling: "取消中",
  cloning: "拉取中",
};

export const STATE_LABELS: Record<string, string> = {
  starting: "启动中",
  healthy: "运行中",
  unhealthy: "不健康",
  stopped: "已停止",
  error: "异常",
};

export const PIPELINE_LABELS: Record<string, string> = {
  failing: "失败收尾中",
  canceling: "取消中",
  canceled: "已取消",
  queued: "排队中",
  building: "构建中",
  deploying: "部署中",
  done: "完成",
  failed: "失败",
};

export function statusTone(state: string): StatePillTone {
  if (state === "canceled") {
    return "neutral";
  }
  if (state === "healthy" || state === "done") {
    return "success";
  }
  if (state === "error" || state === "failed" || state === "unhealthy") {
    return "danger";
  }
  return "warning";
}
