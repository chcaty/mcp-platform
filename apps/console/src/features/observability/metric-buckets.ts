import type { ToolMetricMinute } from "./model";

export const MINUTE_MS = 60_000;

/** Minute alignment uses the Manager's snapshot clock, including its current partial minute. */
export function toolMinuteBuckets(recent: ToolMetricMinute[], windowMinutes: number, generatedAt: number) {
  const currentMinute = Math.floor(generatedAt / MINUTE_MS) * MINUTE_MS;
  const firstMinute = currentMinute - (windowMinutes - 1) * MINUTE_MS;
  const buckets = Array.from({ length: windowMinutes }, (_, index) => ({
    minuteStart: firstMinute + index * MINUTE_MS, success: 0, error: 0, durationSum: 0, count: 0,
  }));
  for (const item of recent) {
    const index = (item.minuteStart - firstMinute) / MINUTE_MS;
    if (!Number.isInteger(index) || index < 0 || index >= windowMinutes) continue;
    const bucket = buckets[index]!;
    bucket.success += item.success;
    bucket.error += item.error;
    bucket.durationSum += item.durationSum;
    bucket.count += item.count;
  }
  return buckets;
}
