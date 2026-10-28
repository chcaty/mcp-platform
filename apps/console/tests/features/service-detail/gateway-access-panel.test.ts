import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import {
  GatewayAccessPanel,
  gatewayAggregateUrl,
  gatewayClusterAggregateUrl,
  gatewayServiceUrl,
  internalAddress,
} from "../../../src/features/service-detail/gateway-access-panel";

describe("Gateway addresses shown on the service page", () => {
  it("uses GATEWAY_PUBLIC_BASE_URL and encodes the service id", () => {
    expect(gatewayServiceUrl("https://mcp.example.com/", "sales report")).toBe(
      "https://mcp.example.com/mcp/sales%20report",
    );
    expect(gatewayAggregateUrl("https://mcp.example.com/")).toBe("https://mcp.example.com/mcp");
    // The in-cluster entry is the Gateway Service itself, never a per-server path.
    expect(gatewayClusterAggregateUrl("http://gateway.mcp-server.svc:8090/")).toBe(
      "http://gateway.mcp-server.svc:8090/mcp",
    );
  });

  it("renders the service and aggregate addresses with independent copy buttons", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "material-ratio",
      publicBaseUrl: "https://gateway.example.com",
    }));
    expect(html).toContain("https://gateway.example.com/mcp/material-ratio");
    expect(html).toContain("https://gateway.example.com/mcp");
    expect(html.match(/aria-label="复制服务地址：/g)).toHaveLength(1);
    expect(html.match(/aria-label="复制聚合地址：/g)).toHaveLength(1);
    // No in-cluster address is known here, so no cluster row is invented.
    expect(html).not.toContain("集群内网关");
  });

  it("shows an explicit configuration error instead of guessing from the browser origin", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "material-ratio",
      publicBaseUrl: "",
    }));
    expect(html).toContain("调用地址不可用");
    expect(html).toContain("GATEWAY_PUBLIC_BASE_URL");
    expect(html).not.toContain("/mcp/material-ratio");
  });
});

describe("In-cluster Gateway entry on the service page", () => {
  it("lists the Gateway Service single-service and aggregate entries", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "weather",
      publicBaseUrl: "https://gateway.example.com",
      clusterBaseUrl: "http://mcp-platform-gateway.mcp-server.svc:8090",
    }));
    expect(html).toContain("集群内服务");
    expect(html).toContain("集群内网关");
    expect(html).toContain("http://mcp-platform-gateway.mcp-server.svc:8090/mcp/weather");
    expect(html).toContain("http://mcp-platform-gateway.mcp-server.svc:8090/mcp");
    expect(html.match(/aria-label="复制集群内服务地址：/g)).toHaveLength(1);
    expect(html.match(/aria-label="复制集群内网关地址：/g)).toHaveLength(1);
    // The in-cluster pair mirrors the public one and stays after it. Order is
    // asserted on the copy labels: they carry the address, so the section prose
    // cannot shift the match.
    expect(html.indexOf("复制服务地址：")).toBeLessThan(html.indexOf("复制集群内服务地址："));
    expect(html.indexOf("复制集群内服务地址：")).toBeLessThan(html.indexOf("复制集群内网关地址："));
  });

  it("shows only the in-cluster addresses when no public Gateway origin is configured", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "weather",
      publicBaseUrl: "",
      clusterBaseUrl: "http://mcp-platform-gateway.mcp-server.svc:8090",
    }));
    expect(html).not.toContain("调用地址不可用");
    expect(html).toContain("未配置可用的 GATEWAY_PUBLIC_BASE_URL");
    expect(html).toContain("http://mcp-platform-gateway.mcp-server.svc:8090/mcp/weather");
    expect(html).toContain("http://mcp-platform-gateway.mcp-server.svc:8090/mcp");
    expect(html).not.toContain("https://gateway.example.com");
  });
});

describe("In-cluster address on the service page", () => {
  const kubernetesProvenance = {
    id: "weather", origin: "deployment" as const, owners: ["deployment" as const], running: true,
    deployment: { state: "healthy", driver: "kubernetes", internalUrl: "http://mcp-weather.mcp-multinode.svc:8080/mcp" },
  };

  it("only offers an in-cluster address for a Kubernetes deployment", () => {
    expect(internalAddress(kubernetesProvenance.deployment)).toBe("http://mcp-weather.mcp-multinode.svc:8080/mcp");
    // A docker deployment records the container's bridge IP, which changes on
    // every recreate, so it must not be offered as a call address.
    expect(internalAddress({ state: "healthy", driver: "docker", internalUrl: "http://172.17.0.4:8080/mcp" })).toBeUndefined();
    // External/source-discovered servers have no deployment at all.
    expect(internalAddress(undefined)).toBeUndefined();
    expect(internalAddress({ state: "stopped", driver: "kubernetes" })).toBeUndefined();
    expect(internalAddress({ state: "healthy", driver: "kubernetes", internalUrl: "   " })).toBeUndefined();
  });

  it("shows no in-cluster row for a docker deployment", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "weather",
      publicBaseUrl: "https://gateway.example.com",
      provenance: {
        id: "weather", origin: "deployment" as const, owners: ["deployment" as const], running: true,
        deployment: { state: "healthy", driver: "docker", internalUrl: "http://172.17.0.4:8080/mcp" },
      },
    }));
    expect(html).not.toContain("K8s 内部直连");
    expect(html).not.toContain("172.17.0.4");
    expect(html).toContain("https://gateway.example.com/mcp/weather");
  });

  it("lists the direct address last, after the Gateway addresses", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "weather",
      publicBaseUrl: "https://gateway.example.com",
      clusterBaseUrl: "http://mcp-platform-gateway.mcp-server.svc:8090",
      provenance: kubernetesProvenance,
    }));
    expect(html).toContain("K8s 内部直连");
    expect(html).toContain("http://mcp-weather.mcp-multinode.svc:8080/mcp");
    expect(html).toContain("https://gateway.example.com/mcp/weather");
    expect(html.match(/aria-label="复制K8s 内部直连地址：/g)).toHaveLength(1);
    expect(html.match(/aria-label="复制服务地址：/g)).toHaveLength(1);
    expect(html.match(/aria-label="复制聚合地址：/g)).toHaveLength(1);
    expect(html.match(/aria-label="复制集群内服务地址：/g)).toHaveLength(1);
    expect(html.match(/aria-label="复制集群内网关地址：/g)).toHaveLength(1);
    // Order: 当前服务 → 聚合入口 → 集群内服务 → 集群内网关 → K8s 内部直连.
    expect(html.indexOf("复制服务地址：")).toBeLessThan(html.indexOf("复制聚合地址："));
    expect(html.indexOf("复制聚合地址：")).toBeLessThan(html.indexOf("复制集群内服务地址："));
    expect(html.indexOf("复制集群内服务地址：")).toBeLessThan(html.indexOf("复制集群内网关地址："));
    expect(html.indexOf("复制集群内网关地址：")).toBeLessThan(html.indexOf("复制K8s 内部直连地址："));
  });

  it("keeps the direct address reachable when no gateway base URL is configured", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "weather",
      publicBaseUrl: "",
      provenance: kubernetesProvenance,
    }));
    // Only in-cluster rows remain; the public rows and the error card are gone.
    expect(html).not.toContain("调用地址不可用");
    expect(html).toContain("未配置可用的 GATEWAY_PUBLIC_BASE_URL");
    expect(html).toContain("K8s 内部直连");
    expect(html).toContain("http://mcp-weather.mcp-multinode.svc:8080/mcp");
  });

  it("omits the direct row for a server that is not deployment-backed", () => {
    const html = renderToStaticMarkup(React.createElement(GatewayAccessPanel, {
      serverId: "weather",
      publicBaseUrl: "https://gateway.example.com",
      provenance: { id: "weather", origin: "config", owners: ["config"], running: false },
    }));
    expect(html).not.toContain("K8s 内部直连");
    expect(html).not.toContain("集群内网关");
    expect(html).toContain("https://gateway.example.com/mcp/weather");
  });
});
