import { describe, expect, it } from "vitest";
import { formatConsoleLocation, parseConsoleLocation, shouldReplaceHistory, type ConsoleLocation } from "../../../src/app/navigation/console-location";

describe("Console deep links", () => {
  it.each(["天气/城市?深圳&版本=#1", "repo+name %20", "工具:💡"])("round-trips a service ID containing %s", (serviceId) => {
    const location: ConsoleLocation = { section: "servers", serviceId, tab: "resources" };
    expect(parseConsoleLocation(formatConsoleLocation(location))).toMatchObject(location);
    expect(new URLSearchParams(formatConsoleLocation(location)).get("service")).toBe(serviceId);
  });

  it("round-trips repository IDs independently from service selection", () => {
    const repoId = "仓库/finance?branch=main&tag=#v1";
    expect(parseConsoleLocation(formatConsoleLocation({ section: "repositories", repoId }))).toMatchObject({ section: "repositories", repoId });
    expect(formatConsoleLocation({ section: "repositories", repoId, serviceId: "hidden", tab: "tools" })).not.toContain("service=");
  });

  it.each(["app", "tools", "resources", "prompts", "declarations", "connection"])("accepts the %s service tab", (tab) => {
    expect(parseConsoleLocation(`?service=weather&tab=${tab}`).tab).toBe(tab);
  });

  it.each(["servers", "publications", "repositories", "observability", "settings"])("accepts the %s section", (section) => {
    expect(parseConsoleLocation(`?section=${section}`).section).toBe(section);
  });

  it("falls back safely for unknown sections and tabs and ignores unrelated parameters", () => {
    expect(parseConsoleLocation("?section=admin&tab=script&service=weather&token=secret")).toEqual({ section: "servers", serviceId: "weather", tab: undefined, repoId: undefined });
    expect(parseConsoleLocation("?tab=tools").tab).toBeUndefined();
    expect(parseConsoleLocation("?section=settings&service=weather&tab=tools&repo=private")).toEqual({ section: "settings", serviceId: undefined, tab: undefined, repoId: undefined });
    expect(formatConsoleLocation(parseConsoleLocation("?section=servers&service=weather&token=secret"))).toBe("?service=weather");
    expect(formatConsoleLocation({ section: "servers" })).toBe("");
  });
});

describe("Console browser history policy", () => {
  it.each([
    [{ section: "servers" }, { section: "servers", serviceId: "default" }, true],
    [{ section: "servers", serviceId: "one", tab: "tools" }, { section: "servers", serviceId: "one", tab: "resources" }, true],
    [{ section: "servers", serviceId: "one" }, { section: "servers", serviceId: "two" }, false],
    [{ section: "repositories" }, { section: "repositories", repoId: "default" }, true],
    [{ section: "repositories", repoId: "one" }, { section: "repositories", repoId: "two" }, false],
    [{ section: "servers", serviceId: "one" }, { section: "repositories", repoId: "one" }, false],
    [{ section: "settings" }, { section: "settings" }, true],
  ] satisfies [ConsoleLocation, ConsoleLocation, boolean][])("chooses replacement for %j → %j: %s", (current, next, replace) => {
    expect(shouldReplaceHistory(current, next)).toBe(replace);
  });
});
