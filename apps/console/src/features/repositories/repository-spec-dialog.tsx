import { useState } from "react";
import { BookOpen, Copy } from "lucide-react";
import { FormDialog } from "../../components/form-dialog";
import { Button } from "../../components/button";

const SPEC_DIR_LAYOUT = `my-mcps/                     ← Git 仓库根（先在“设置”注册，再回本页同步扫描）
├─ README.md                 ← 可选：维护说明
├─ weather/                  ← 一个 MCP = 一个独立子目录
│  ├─ Dockerfile             ← 必选：产出可运行的 MCP 镜像
│  ├─ mcp.yaml               ← 推荐：声明端口/探针/环境变量/构建参数/tag/副本与伸缩
│  └─ server.py              ← 你的实现
└─ report/                   ← 第二个 MCP
   ├─ Dockerfile
   └─ mcp.yaml`;

const SPEC_MCP_YAML = `# 放在 MCP 目录内；含 mcp.yaml 的目录即一个 MCP（同目录必须有 Dockerfile）
id: weather                # 全局唯一：字母/数字开头，可含 - _（也是路由/容器名）
displayName: Weather MCP   # 可选：显示名

# image:                  # 可选；默认 <IMAGE_NAMESPACE>/<id>，无需覆盖可整段删除
#   name: registry.example.com/mcp/weather
#   tags: [v1]            # 额外 tag（主 tag = 构建时刻的时间戳）

build:                     # 可选；默认 context: . + dockerfile: Dockerfile
  context: .              # 相对该 MCP 目录；禁止 ..
  dockerfile: Dockerfile
  # buildArgs:            # 构建期 ARG（与运行期 env 不同）
  #   PYTHON_VERSION: "3.12"

runtime:
  port: 8080              # 必填：容器内 HTTP 监听端口 1-65535
  healthPath: /health     # 默认；GET 必须返回 2xx
  mcpPath: /mcp           # 默认；Streamable HTTP 的 MCP 端点
  # endpoints:            # 可选：同一容器暴露 >=2 个 MCP 端点（见下方“多端点模板”）；声明后不能再写 mcpPath
  env:                    # 运行期环境变量（值必须是字符串字面量，部署时注入容器）
    LOG_LEVEL: info
    EXTERNAL_API_URL: https://api.example.com
  # docker:               # 可选：Docker 驱动参数（K8s 驱动会做映射）
  #   volumes: { data: /var/lib/mcp }
  #   resources: { cpus: 0.5, memory: 512m }
  # replicas: 3           # 可选：K8s 副本数 1-100，默认 1；Docker 下不生效
  # autoscaling:          # 可选：K8s 自动扩缩（不写 = 无 HPA）；Docker 下不生效
  #   enabled: true
  #   minReplicas: 1      # 默认 1
  #   maxReplicas: 10     # 默认 10
  #   targetActiveTasksPerReplica: 5   # 默认 5；按活跃任务数扩缩
  #   cpuUtilization: 70  # 可选：追加 CPU 利用率指标，需同时写 resources.cpus`;

/** 单服务多端点：一个镜像/工作负载展开注册多个网关服务（docs §2 runtime.endpoints）。 */
const SPEC_ENDPOINTS_YAML = `# 同一个后端进程挂了多个 MCP 端点（/mcp1、/mcp2…）时：
# 仍只构建一个镜像、部署一个工作负载，但每个端点注册为独立的网关服务 /mcp/<serverId>
id: weather
displayName: Weather

runtime:
  port: 8080
  healthPath: /health
  # 声明 endpoints（至少 2 个）后不能再写 mcpPath；单个端点继续用 mcpPath
  endpoints:
    - path: /mcp1          # 必须 / 开头；serverId 默认 = weather-mcp1
    - path: /mcp2
      id: report           # 可选覆盖 serverId；默认 = <mcpId>-<路径段>
      displayName: 报表 MCP  # 可选覆盖展示名；默认 = <displayName> (<path>)`;

const SPEC_DOCKERFILE = `FROM python:3.12-slim

# 平台约定：容器统一使用上海时区（日志/定时任务/时间函数不受宿主机时区影响）
ENV TZ=Asia/Shanghai
RUN apt-get update && apt-get install -y --no-install-recommends tzdata \\
    && ln -snf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \\
    && echo Asia/Shanghai > /etc/timezone \\
    && rm -rf /var/lib/apt/lists/*

WORKDIR /srv/mcp
COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt
COPY server.py ./

ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1

# 平台要求：容器内监听 0.0.0.0:<runtime.port>，并提供 GET healthPath 返回 2xx
EXPOSE 8080
CMD ["python", "server.py"]`;

/** Code block with a one-click copy button. */
function CodeBlock({ label, code }: { label: string; code: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch { /* clipboard unavailable: keep the block readable */ }
  };
  return <div className="overflow-hidden rounded-ui border border-border bg-surface-subtle">
    <div className="flex min-h-10 items-center gap-2 border-b border-border px-3 text-xs text-copy [&>span]:mr-auto [&>em]:text-success [&>em]:not-italic"><span>{label}</span>{copied && <em>已复制</em>}<Button size="sm" onClick={() => void copy()}><Copy size={13} />{copied ? "已复制" : "复制"}</Button></div>
    <pre className="m-0 max-h-[420px] overflow-auto whitespace-pre p-4 font-mono text-xs leading-5 text-ink">{code}</pre>
  </div>;
}

/** An in-progress build/deploy/one-click operation shown in a live log dialog. */

export function RepositorySpecDialog({ onClose }: { onClose: () => void }) {
  return <FormDialog open onClose={onClose} icon={BookOpen} title="MCP 仓库接入规范" description="Dockerfile 与 mcp.yaml 的目录、构建和部署约定。" closeLabel="关闭规范" panelClassName="max-w-[920px]" bodyClassName="px-6 py-5 max-sm:p-4">
            <section className="mt-6 first:mt-0 [&>h3]:mb-2 [&>h3]:text-sm [&>h3]:font-semibold">
              <h3>一、目录结构</h3>
              <ul className="mb-3 flex list-none flex-col gap-1 p-0 text-xs leading-5 text-copy [&_strong]:font-medium [&_strong]:text-ink [&_code]:font-mono [&_code]:text-xs [&_code]:text-copy">
                <li>支持“仓库根即单个 MCP”：根目录放 mcp.yaml + Dockerfile 即可（mcp.yaml 缺省 id 时用仓库 id）。根目录只有 Dockerfile、其下也没有任何 mcp.yaml，同样视为单个 MCP，id 默认等于仓库 id。</li>
                <li>目录扫描规则见下方第四节；冲突/缺失会在本页显示为“扫描提示”，不会静默猜测。</li>
              </ul>
              <CodeBlock label="仓库布局示例" code={SPEC_DIR_LAYOUT} />
            </section>

            <section className="mt-6 first:mt-0 [&>h3]:mb-2 [&>h3]:text-sm [&>h3]:font-semibold">
              <h3>二、mcp.yaml（可选，推荐声明端口/探针/环境变量）</h3>
              <ul className="mb-3 flex list-none flex-col gap-1 p-0 text-xs leading-5 text-copy [&_strong]:font-medium [&_strong]:text-ink [&_code]:font-mono [&_code]:text-xs [&_code]:text-copy">
                <li>不写 mcp.yaml 也能被识别：默认 id=目录名、port 8080、healthPath=/health、mcpPath=/mcp；需要改默认值或注入环境变量时再写。</li>
                <li><strong>runtime.env 声明非敏感默认值</strong>；部署弹窗可新增、覆盖或移除变量。口令不要提交到仓库，请在部署时选择 Secret 引用。</li>
                <li>runtime.port 必填（1–65535）；healthPath 的 GET 必须返回 2xx；mcpPath 是 Streamable HTTP 的 MCP 端点。build.buildArgs 只是“构建期”变量。</li>
                <li>需要 <strong>多副本 / 自动伸缩</strong>时声明 <code>runtime.replicas</code> 或 <code>runtime.autoscaling</code>：<strong>仅 Kubernetes 生效</strong>。HPA 默认使用活跃任务指标 <code>mcp_active_tasks</code>，同步调用可补充 CPU 指标；多副本还需确认业务状态共享、任务存储和亲和策略。前置条件见 <code>docs/operations.md</code>「多副本与任务」及「自动伸缩」。</li>
                <li>同一进程挂多个 MCP 端点（/mcp1、/mcp2…）时用 <code>runtime.endpoints</code> 声明：仍只构建一个镜像、部署一个工作负载，但每个端点注册为<strong>独立网关服务</strong>（<code>/mcp/&lt;serverId&gt;</code>，聚合 <code>/mcp</code> 里也各自出现）。端点 serverId 默认 = &lt;mcpId&gt;-&lt;路径段&gt;（如 weather + /mcp1 → weather-mcp1），可在端点里用 id 覆盖。</li>
                <li>endpoints 至少声明 2 个，路径必须唯一且以 / 开头；声明 endpoints 后不能再写 mcpPath（单个端点继续用 mcpPath）。id 与仓库内其它 MCP/端点冲突或非法会报“扫描提示”，该 MCP 不入库。</li>
                <li>「构建 / 部署 / 一键部署 / 回滚」仍按整个 MCP 操作一次（一个镜像、一个工作负载；Docker 下恒为一个容器），部署成功后按端点展开注册；多端点 MCP 不能使用“自定义部署实例 id”（Console 的 MCP ID 覆盖会被禁用）。访问控制（accessGrants）按端点 serverId 授权；删除该服务会级联移除全部端点。</li>
                <li>mcp.yaml 会随仓库进 Git：密钥/口令不要写在这里（平台另有 secret 注入机制，属独立主题）。</li>
              </ul>
              <CodeBlock label="mcp.yaml 模板" code={SPEC_MCP_YAML} />
              <CodeBlock label="多端点 mcp.yaml（runtime.endpoints）" code={SPEC_ENDPOINTS_YAML} />
            </section>

            <section className="mt-6 first:mt-0 [&>h3]:mb-2 [&>h3]:text-sm [&>h3]:font-semibold">
              <h3>三、Dockerfile（必选）</h3>
              <ul className="mb-3 flex list-none flex-col gap-1 p-0 text-xs leading-5 text-copy [&_strong]:font-medium [&_strong]:text-ink [&_code]:font-mono [&_code]:text-xs [&_code]:text-copy">
                <li>最终镜像必须能启动 <strong>Streamable HTTP MCP</strong>（HTTP JSON-RPC，不是 stdio），监听 0.0.0.0:&lt;runtime.port&gt;。</li>
                <li>启动后 GET healthPath 返回 2xx 是健康门槛；SDK 不提供 /health 时请在服务里加一个，或把 mcp.yaml 的 healthPath 改成真实可 2xx 的路径。</li>
                <li>建议非 root 用户运行；业务日志输出到容器 stdout/stderr 即可；EXPOSE 与 runtime.port 保持一致。</li>
                <li>建议统一容器时区为上海：<code>ENV TZ=Asia/Shanghai</code>；Debian/Ubuntu 系基础镜像需先装 <code>tzdata</code>（下方模板已含）。日志与时间函数按 CST，不随宿主机/UTC 漂移。</li>
              </ul>
              <CodeBlock label="最小 Dockerfile（Python FastMCP）" code={SPEC_DOCKERFILE} />
            </section>

            <section className="mt-6 first:mt-0 [&>h3]:mb-2 [&>h3]:text-sm [&>h3]:font-semibold">
              <h3>四、扫描判定与部署约定（速查）</h3>
              <ul className="mb-3 flex list-none flex-col gap-1 p-0 text-xs leading-5 text-copy [&_strong]:font-medium [&_strong]:text-ink [&_code]:font-mono [&_code]:text-xs [&_code]:text-copy">
                <li>目录含 mcp.yaml + 对应 Dockerfile → 该目录是一个 MCP，扫描不再深入子目录。</li>
                <li>目录只有 Dockerfile、其下也没有任何 mcp.yaml → 也是一个 MCP（默认值同上；仓库根时默认 id=仓库 id）。</li>
                <li>含 mcp.yaml 但缺 Dockerfile / 清单解析失败 / id 非法或重复 → 报“扫描提示”，不生成条目；.git、.venv 等点开头目录跳过。</li>
                <li>id 只能由字母/数字开头，可含 - _；子目录名与 id 尽量保持稳定，便于回滚与版本对照。</li>
                <li>镜像默认命名 &lt;IMAGE_NAMESPACE&gt;/&lt;id&gt;；tag = 构建时刻的时间戳（每条构建可直接部署）+ mcp.yaml 声明的 tags，不再自动打 git 短 commit 与 latest。</li>
                <li>写好两个文件后 commit &amp; push → 本页“同步” → 处理扫描提示 → 在本仓库的“服务”页签选择 MCP 构建与部署；也可以先构建，再从“构建”页签部署成功的记录。完整说明见 docs/mcp-integration-guide.md。</li>
              </ul>
            </section>
  </FormDialog>;
}

