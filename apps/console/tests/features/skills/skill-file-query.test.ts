import { QueryClient } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { ApiError, type ApiClient } from "../../../src/api";
import { skillFileQuery } from "../../../src/features/skills/queries";

it.each([401, 403, 404, 409])("does not retry a terminal file response (%s)", async (status) => {
  const client = new QueryClient();
  const api = vi.fn(async () => { throw new ApiError("file unavailable", status); }) as ApiClient;
  try {
    await expect(client.fetchQuery(skillFileQuery(api, "test", "review", "revision", "guide.md"))).rejects.toMatchObject({ status });
    expect(api).toHaveBeenCalledTimes(1);
  } finally { client.clear(); }
});
