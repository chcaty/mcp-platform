# Git 仓库配置与同步

生产环境可用声明式 JSON 文件管理仓库。设置 `MCP_REPOSITORIES_FILE` 后，文件中的 `repositories` 数组是仓库定义的唯一来源；Manager 启动时读取、校验并同步启用的仓库。修改文件后需要重启 Manager。控制台仍显示仓库状态并允许手动同步，但不提供仓库新增、编辑和删除；相应 API 返回 409。

```json
{
  "version": 1,
  "repositories": [
    {
      "id": "team-mcps",
      "url": "https://git.example.com/team/mcps.git",
      "ref": "main",
      "auth": "https-token",
      "secretRef": "env:MCP_GIT_TOKEN",
      "enabled": true,
      "mcpSelection": { "mcpIds": ["weather-mcp"] }
    }
  ]
}
```

`mcpSelection.mcpIds` 填仓库**顶层目录名**。不填则检出并扫描全部目录。仓库凭据通过 `secretRef` 引用环境变量或文件，不要把令牌和私钥写入 JSON。仓库从文件中移除时，目录记录会移除，但已有工作区不会自动删除；需要时由运维人员清理。未设置 `MCP_REPOSITORIES_FILE` 时保持原有的控制台/API 管理方式。

## Docker Compose

将 `deploy/docker/repositories.example.json` 复制为 `deploy/docker/repositories.json` 并修改仓库信息，通过环境变量 `MCP_GIT_TOKEN` 提供示例中的 HTTPS 凭据，然后使用两个 Compose 文件启动：

```sh
docker compose -f deploy/docker/compose.yaml -f deploy/docker/compose.repositories.yaml up -d
```

附加 Compose 文件把仓库文件只读挂载到 Manager。相对挂载路径按第一个 Compose 文件所在目录解析。

## Kubernetes / Helm

在 Helm release 的 namespace 创建包含 `repositories.json` 键的 ConfigMap，再设置 `git.repositoriesExistingConfigMap` 为该 ConfigMap 名称。Chart 会只读挂载文件并设置 `MCP_REPOSITORIES_FILE`。示例中的 HTTPS Token 可放在 key 为 `token` 的 Secret，再设置 `git.httpsTokenExistingSecret`；SSH 仓库可使用 `git.existingSecret` 或仓库专属密钥。

```sh
kubectl -n mcp-platform create configmap mcp-repositories --from-file=repositories.json=deploy/docker/repositories.json
kubectl -n mcp-platform create secret generic mcp-git-token --from-file=token=/path/to/token-file
helm upgrade --install mcp-platform deploy/helm/mcp-platform -n mcp-platform \
  --set git.repositoriesExistingConfigMap=mcp-repositories \
  --set git.httpsTokenExistingSecret=mcp-git-token
```

修改 ConfigMap 后重新部署/重启 Manager 才会重新读取文件。

## 同步与传输量

普通分支或标签通过远端引用定位。配置 `mcpSelection` 且远端支持 Git `filter` 时，Manager 以 `blob:none` 部分克隆浅抓取所选引用最近一层提交，再补取根目录文件及所选顶层目录中的 blob。后续更新同样使用过滤抓取，并只补取新出现的所选文件。未选目录的树结构仍会传输，但其文件内容不会传输；这能减少大型仓库中未选目录的网络下载量和本地存储。构建时只导出目标 MCP 所在顶层目录和根文件，不要求补齐整个仓库。

按对象 ID 补取 blob 需要远端允许请求可达对象（例如自建 Git 服务配置 `uploadpack.allowReachableSHA1InWant=true`）。远端虽支持过滤却拒绝此请求时，Manager 回退为抓取该提交的完整浅层 pack，确保同步可用，此次同步不会获得按目录节省 blob 流量的收益。远端不支持 `filter` 时回退为仅选定引用的普通浅克隆。未配置 `mcpSelection` 时使用普通浅克隆。

远端不支持浅抓取时，首次克隆回退为仅选定引用的完整历史；这时仍能避免拉取其他分支。过滤抓取也会在远端不支持浅抓取时保留 `blob:none`，但会抓取该引用的完整历史元数据。

固定 40 位提交 SHA 没有可用的分支或标签引用，保留完整抓取以确保能够解析；本地路径和 `file://` 仓库也保留完整复制行为。已有完整检出的仓库不会自动转换为部分克隆或缩小历史磁盘占用；需要重建该仓库的 Manager 检出目录才能享受新的传输策略。
