"""Exercise real local-process hosting with isolated Manager and Gateway state."""

from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import signal
import subprocess
import time

from common import AcceptanceError, ApiClient, Suite, clean_environment, decode_echo, free_port, wait_for


def require(condition, message):
    if not condition:
        raise AcceptanceError(message)


def write_text(path, content):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + ".acceptance-new")
    temporary.write_text(content)
    temporary.replace(path)


class LocalAcceptance:
    def __init__(self, args, suite):
        self.root = args.run_root.resolve()
        self.repo = args.repo_root.resolve()
        self.bins = args.bin_dir.resolve()
        self.suite = suite
        self.manager_port, self.gateway_port = free_port(), free_port()
        self.manager_url = f"http://127.0.0.1:{self.manager_port}"
        self.gateway_url = f"http://127.0.0.1:{self.gateway_port}"
        self.control_token, self.console_token, self.download_secret = [secrets.token_hex(24) for _ in range(3)]
        suite.redactions.extend([self.control_token, self.console_token, self.download_secret])
        suite.details.update({"runRoot": str(self.root), "manager": self.manager_url, "gateway": self.gateway_url,
                              "customWatchFiles": ["mcp.yaml", "version.txt"], "completed": False})
        self.api = ApiClient(self.manager_url, self.console_token)
        self.mcp_api = ApiClient(self.manager_url)
        self.management_code = None
        self.authorization_id = None
        self.mcp_version = "2025-11-25"
        self.mcp_request_id = 0
        self.gateway = ApiClient(self.gateway_url)
        self.processes = {}
        self.logs = []
        self.manifests = {}
        self.before_reload = None

    def prepare(self):
        require(not self.root.exists() or not any(self.root.iterdir()), "run-root must be empty; retain old evidence and use another run-root")
        (self.root / "sources").mkdir(parents=True)
        (self.root / "logs").mkdir()
        for binary in ["manager", "gateway", "fixture"]:
            require((self.bins / binary).is_file(), f"Missing acceptance binary {binary}")

    def environment(self, role):
        values = {
            "PLATFORM_ROOT": self.root, "NODE_ENV": "test", "AUTH_MODE": "none", "DATA_BACKEND": "json",
            "INTERNAL_SERVICE_TOKEN": self.control_token, "GATEWAY_CONTROL_TOKEN": self.control_token,
            "GATEWAY_DOWNLOAD_SECRET": self.download_secret, "MANAGER_GATEWAY_TOKEN": self.control_token,
            "ANONYMOUS_SUBJECT": "acceptance", "ANONYMOUS_USERNAME": "acceptance", "ANONYMOUS_ROLES": "mcp-admin",
            "GATEWAY_PUBLIC_BASE_URL": self.gateway_url, "GATEWAY_POLL_INTERVAL_MS": "200",
        }
        if role == "manager":
            values.update({
                "PORT": self.manager_port, "MANAGER_HOST": "127.0.0.1", "BASE_URL": self.manager_url,
                "MANAGER_CONSOLE_TOKEN": self.console_token, "PLATFORM_HOSTING_MODE": "local",
                "MANAGER_MCP_ENABLED": "true", "MANAGER_MCP_WRITE_ENABLED": "true",
                "ENABLE_SOURCE_MCP": "true", "DISABLE_RUNTIME_CONTROL": "true",
                "MCP_SOURCES_DIR": self.root / "sources", "MCP_DATA_DIR": self.root / "state",
                "PLATFORM_CONFIG_PATH": self.root / "config/platform.json", "AUDIT_LOG_PATH": self.root / "state/audit.jsonl",
                "LOCAL_MCP_RUNTIME_DIR": self.root / "runtimes", "LOCAL_MCP_WATCH_POLL_MS": "200",
                "LOCAL_MCP_WATCH_FILES": "mcp.yaml,version.txt", "LOCAL_MCP_DRAIN_MS": "1000",
                "LOCAL_MCP_START_TIMEOUT_MS": "30000", "GATEWAY_INTERNAL_URL": self.gateway_url,
                "GATEWAY_NODES": "acceptance=" + self.gateway_url,
            })
        else:
            values.update({
                "GATEWAY_PORT": self.gateway_port, "GATEWAY_CONTROL_ADDRESS": self.manager_url,
                "GATEWAY_LKG_PATH": self.root / "gateway/lkg.json", "GATEWAY_AUDIT_PATH": self.root / "gateway/audit.jsonl",
                "GATEWAY_METRICS_ENABLED": "false", "GATEWAY_RATE_LIMIT_ENABLED": "false",
            })
        return clean_environment(values)

    def start(self, role):
        log = (self.root / "logs" / f"{role}.log").open("ab")
        self.logs.append(log)
        process = subprocess.Popen([str(self.bins / role)], cwd=self.root, env=self.environment(role),
                                   stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        self.processes[role] = process
        return process

    def start_services(self):
        self.start("manager")
        wait_for("Manager health", lambda: self.api.call("GET", "/health", timeout=2), timeout=40)
        self.start("gateway")
        wait_for("Gateway readiness", lambda: self.gateway.call("GET", "/health/ready", timeout=2), timeout=30)

    def setup(self):
        require(not list(self.api.cookie_jar), "Trusted Console should not need a session cookie")
        require(self.api.call("GET", "/api/settings/mode")["mode"] == "local", "Wrong hosting mode")
        status = self.api.call("GET", "/api/authorization-codes/status")
        require(status["enabled"] and status["writeEnabled"], "Management MCP gates were not enabled")

    def add_source(self, name, version="v1", delay=0, version_file="version.yaml"):
        directory = self.root / "sources" / name
        write_text(directory / version_file, version)
        # Local discovery deliberately shares the repository scanner's boundary.
        # This declaration is not built: development.startCommand owns execution.
        write_text(directory / "Dockerfile", "# Local acceptance fixture, executed through development.startCommand.\nFROM scratch\n")
        manifest = {"id": name, "displayName": name, "runtime": {"port": 8080, "healthPath": "/health", "mcpPath": "/mcp"},
                    "development": {"runtime": "command", "startCommand": [str(self.bins / "fixture")], "autoRestart": True,
                                    "env": {"VERSION_FILE": "${PLUGIN_ROOT}/" + version_file, "FIXTURE_START_DELAY_MS": str(delay)}}}
        self.manifests[name] = json.dumps(manifest, indent=2) + "\n"
        write_text(directory / "mcp.yaml", self.manifests[name])

    def server(self, name):
        return next((server for server in self.api.call("GET", "/api/servers", timeout=3)
                     if server["id"] == name and server["status"] == "connected"), None)

    def echo(self, name="z-fast", message="local-acceptance"):
        return decode_echo(self.api.call("POST", f"/api/playground/{name}/tools/echo/call", {"arguments": {"message": message}}))

    def incremental_start(self):
        started = time.monotonic()
        self.add_source("a-slow", delay=9000)
        self.add_source("z-fast")
        wait_for("fast source ready independently of slow source", lambda: self.server("z-fast"), timeout=15)
        slow_was_ready = self.server("a-slow") is not None
        self.suite.details["initialReadiness"] = {"fastSeconds": round(time.monotonic() - started, 3), "slowAlreadyReady": slow_was_ready}
        require(not slow_was_ready, "Fast source was not visible until the slow source completed")
        require(self.echo()["version"] == "v1", "Fast source did not accept a call while slow source started")
        wait_for("slow source becomes ready", lambda: self.server("a-slow"), timeout=20)
        self.suite.details["initialReadiness"]["slowSeconds"] = round(time.monotonic() - started, 3)

    def skills(self):
        directory = self.root / "sources" / ".agents" / "skills" / "review"
        write_text(directory / "SKILL.md", "---\nname: review\ndescription: Review internal code\n---\n# Local review\n")
        write_text(directory / "references" / "guide.md", "first guide")
        listing = self.api.call("GET", "/api/skills?q=review")
        require(listing["total"] == 1, "Local Skill was not discovered")
        entry = listing["items"][0]
        require(entry["source"] == "local" and entry["commit"].startswith("local-"), "Local Skill used repository provenance")
        detail = self.api.call("GET", "/api/skills/" + entry["id"])
        require("# Local review" in detail["body"], "Skill instructions unavailable")
        from urllib.parse import urlencode
        file_path = "/api/skills/" + entry["id"] + "/file?"
        query = {"commit": entry["commit"], "path": "references/guide.md"}
        require(self.api.call("GET", file_path + urlencode(query))["content"] == "first guide", "Local reference unavailable")
        write_text(directory / "references" / "guide.md", "second guide")
        self.api.call("GET", file_path + urlencode(query), expected=409)
        query["path"] = "../private"
        self.api.call("GET", file_path + urlencode(query), expected=404)
        mode = self.api.call("GET", "/api/settings/mode")
        require(not mode["capabilities"]["repositories"] and not mode["capabilities"]["builds"], "Skill discovery changed local hosting capabilities")
        self.api.call("GET", "/api/repositories", expected=409)
        self.suite.details["skills"] = {"source": "local", "staleFileRejected": True, "modeBoundaryPreserved": True}

    def capabilities(self):
        wait_for("both initial sources become usable", lambda: self.server("a-slow") and self.server("z-fast"), timeout=35)
        result = self.echo(message="real-sdk-call")
        require(result["message"] == "real-sdk-call" and result["version"] == "v1", "Echo result mismatch")
        resource = self.api.call("POST", "/api/playground/z-fast/resources/read", {"uri": "fixture://version"})
        require(resource["contents"][0]["text"] == "v1", "Resource read failed")
        prompt = self.api.call("POST", "/api/playground/z-fast/prompts/fixture_prompt/get", {"arguments": {}})
        require("v1" in prompt["messages"][0]["content"]["text"], "Prompt response failed")
        command = subprocess.run([str(self.bins / "fixture"), "-call-url", self.gateway_url + "/mcp/z-fast", "-message", "direct-sdk"],
                                 capture_output=True, text=True, timeout=35, env=clean_environment({}))
        require(command.returncode == 0, "Official SDK direct Gateway call failed: " + command.stderr[-1000:])
        require(decode_echo(json.loads(command.stdout)["echo"])["message"] == "direct-sdk", "SDK direct call result mismatch")

    def reload(self):
        old = self.echo()
        write_text(self.root / "sources/z-fast/version.yaml", "v2")
        def changed():
            current = self.echo()
            return current if current["version"] == "v2" and current["pid"] != old["pid"] else None
        self.before_reload = wait_for("source update reloads the process", changed, timeout=30)
        self.suite.details["sourceReload"] = {"before": old, "after": self.before_reload}

    def register_external_route(self):
        alias = "acceptance-external"
        internal_path = f"/internal/registry/servers/{alias}"
        headers = {"Authorization": "Bearer " + self.control_token}
        fast_url = self.server("z-fast")["config"]["url"]
        slow_url = self.server("a-slow")["config"]["url"]
        try:
            # Both PUT responses must already describe the new Gateway route.
            status, created = self.mcp_api.request("PUT", internal_path, {"url": fast_url}, headers=headers)
            require(status == 200 and created.get("status") == "connected", "Internal registration returned before the new route was usable")
            require(self.echo(alias)["pid"] == self.echo("z-fast")["pid"], "Internal registration routed to the wrong process")

            updated = self.api.call("PUT", f"/api/servers/{alias}", {
                "displayName": "Acceptance external route", "url": slow_url,
                "transport": "http", "enabled": True, "expose": True,
            })
            require(updated.get("status") == "connected", "Console update returned a disconnected route")
            require(self.echo(alias)["pid"] == self.echo("a-slow")["pid"], "Console update still routed to the old process")
        finally:
            status, _ = self.mcp_api.request("DELETE", internal_path, headers=headers)
            require(status == 200, "Could not remove the temporary external route")

    def invalid_manifest(self):
        old = self.echo()
        write_text(self.root / "sources/z-fast/mcp.yaml", "id: [broken\n")
        try:
            def rejected():
                return next((entry for entry in self.api.call("GET", "/api/service-catalog", timeout=3)
                             if entry["id"] == "z-fast" and entry["observedState"] == "error" and entry.get("error")), None)
            wait_for("bad manifest is visible in the catalog", rejected, timeout=20)
            current = self.echo()
            require(current["pid"] == old["pid"] and current["version"] == old["version"], "Bad manifest displaced the usable process")
        finally:
            write_text(self.root / "sources/z-fast/mcp.yaml", self.manifests["z-fast"])
        wait_for("fixed manifest returns catalog to connected", lambda: next((entry for entry in self.api.call("GET", "/api/service-catalog", timeout=3)
                 if entry["id"] == "z-fast" and entry["observedState"] == "connected" and not entry.get("error")), None), timeout=25)

    def add_third(self):
        old = self.echo()
        self.add_source("third")
        wait_for("new source discovered without restarting Manager", lambda: self.server("third"), timeout=20)
        require(self.echo("third")["version"] == "v1", "New source is not callable")
        current = self.echo()
        require(current["version"] == old["version"] and current["pid"] == old["pid"], "Adding an unrelated source displaced the previous service")

    def custom_watch(self):
        self.add_source("custom-watch", version_file="version.txt")
        wait_for("custom source becomes usable", lambda: self.server("custom-watch"), timeout=20)
        before = self.echo("custom-watch")
        require(before["version"] == "v1", "Custom source initial version mismatch")
        write_text(self.root / "sources/custom-watch/version.txt", "v2")
        def changed():
            current = self.echo("custom-watch")
            return current if current["version"] == "v2" and current["pid"] != before["pid"] else None
        after = wait_for("configured .txt file reloads the source", changed, timeout=20)
        self.suite.details["customFileReload"] = {"before": before, "after": after}

    def publication(self):
        self.api.call("POST", "/api/tool-publications", {"id": "acceptance", "displayName": "Acceptance publication",
                      "draft": [{"exposedName": "echo", "sourceServerId": "z-fast", "sourceToolName": "echo"}]}, expected=201)
        require(self.api.call("POST", "/api/tool-publications/acceptance/validate", {})["valid"], "Publication validation failed")
        self.api.call("POST", "/api/tool-publications/acceptance/publish", {})
        command = subprocess.run([str(self.bins / "fixture"), "-call-url", self.gateway_url + "/mcp/publish/acceptance", "-message", "published"],
                                 capture_output=True, text=True, timeout=35, env=clean_environment({}))
        require(command.returncode == 0, "Published SDK call failed: " + command.stderr[-1000:])
        require(decode_echo(json.loads(command.stdout)["echo"])["message"] == "published", "Published echo mismatch")

    def observations(self):
        private_message = "acceptance-argument-must-not-appear-in-metrics"
        self.echo(message=private_message)
        failed = self.api.call("POST", "/api/playground/z-fast/tools/fail/call", {"arguments": {}})
        require(failed.get("isError") is True, "Fixture failure did not retain its MCP isError status")
        def observed():
            view = self.api.call("GET", "/api/settings/tool-metrics?windowMinutes=15&serverId=z-fast")
            return view if view["summary"]["count"] > 0 and any(call["tool"] == "fail" and call["status"] == "error" for call in view["calls"]) else None
        view = wait_for("real tool requests appear in observability", observed, timeout=15)
        require(view["coverage"]["available"] == 1, "Gateway private metrics were not available")
        require(view["nodes"][0]["enabled"] and view["nodes"][0]["prometheusEnabled"] is False, "Collection is still coupled to Prometheus")
        require(private_message not in json.dumps(view), "Observability retained call arguments")
        require(self.gateway.request("GET", "/metrics")[0] == 404, "Public metrics were unexpectedly exposed")
        require(self.gateway.request("GET", "/internal/tool-metrics")[0] == 401, "Private metrics lacked credential protection")

    def management_request(self, method, params=None, expected=200):
        self.mcp_request_id += 1
        message = {"jsonrpc": "2.0", "id": self.mcp_request_id, "method": method}
        if params is not None:
            message["params"] = params
        headers = {"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": self.mcp_version}
        if self.management_code is not None:
            headers["Authorization"] = "Bearer " + self.management_code
        status, payload = self.mcp_api.request("POST", "/mcp/management", message, headers=headers)
        require(status == expected, f"Management MCP {method} returned HTTP {status}, expected {expected}")
        if expected != 200:
            return payload
        require(isinstance(payload, dict) and payload.get("id") == message["id"] and "error" not in payload,
                f"Management MCP {method} returned an invalid JSON-RPC response")
        require("result" in payload, f"Management MCP {method} omitted its result")
        return payload["result"]

    def initialize_management(self):
        initialized = self.management_request("initialize", {"protocolVersion": self.mcp_version,
                         "capabilities": {}, "clientInfo": {"name": "local-acceptance", "version": "1"}})
        require(isinstance(initialized.get("protocolVersion"), str), "Management MCP did not negotiate a protocol version")
        self.mcp_version = initialized["protocolVersion"]
        status, _ = self.mcp_api.request("POST", "/mcp/management",
                    {"jsonrpc": "2.0", "method": "notifications/initialized"}, headers={
                        "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": self.mcp_version,
                        "Authorization": "Bearer " + self.management_code})
        require(status == 202, "Management MCP did not accept the initialized notification")

    def management_tool(self, name, arguments=None, denied=False):
        result = self.management_request("tools/call", {"name": name, "arguments": arguments or {}})
        require(bool(result.get("isError")) == denied, f"Management MCP tool {name} returned the wrong permission outcome")
        if denied:
            return result
        value = result.get("structuredContent")
        if value is None:
            for block in result.get("content", []):
                if block.get("type") == "text":
                    try:
                        value = json.loads(block["text"])
                        break
                    except (KeyError, ValueError):
                        pass
        if isinstance(value, dict) and set(value) == {"result"}:
            value = value["result"]
        require(value is not None, f"Management MCP tool {name} omitted its structured output")
        return value

    def assert_management_scope(self):
        visible = self.management_tool("list_mcps")
        require(isinstance(visible, list) and [entry["id"] for entry in visible] == ["z-fast"],
                "Scoped management code exposed an unassigned MCP")

    def assert_authorization_metadata(self):
        records = self.api.call("GET", "/api/authorization-codes")
        serialized = json.dumps(records)
        digest = hashlib.sha256(self.management_code.encode()).hexdigest()
        require(self.management_code not in serialized and digest not in serialized and "codeHash" not in serialized,
                "Authorization list exposed raw credential or hash material")
        record = next((item for item in records if item["id"] == self.authorization_id), None)
        require(record is not None and record["enabled"] and record["mcpIds"] == ["z-fast"] and record["permissions"] == ["deploy"],
                "Stored management code lost its explicit enabled state or scope")

    def permissions(self):
        require(ApiClient(self.manager_url).request("GET", "/api/servers")[0] == 403, "Console admission was not enforced")
        trusted = ApiClient(self.manager_url, self.console_token)
        require(trusted.request("GET", "/api/servers")[0] == 200 and not list(trusted.cookie_jar),
                "Trusted Console entrypoint unexpectedly required a login cookie")
        for method, path in [("GET", "/api/auth/status"), ("POST", "/api/auth/setup"),
                             ("POST", "/api/auth/login"), ("POST", "/api/auth/logout"),
                             ("GET", "/api/accounts"), ("POST", "/api/accounts")]:
            require(trusted.request(method, path, {} if method == "POST" else None)[0] == 404,
                    "A removed account or login route remains available")
        self.management_request("tools/list", {}, expected=401)
        created = self.api.call("POST", "/api/authorization-codes", {"name": "Scoped acceptance model",
                                "mcpIds": ["z-fast"], "permissions": ["deploy"]}, expected=201)
        self.management_code = created.get("code")
        require(isinstance(self.management_code, str) and self.management_code, "Authorization creation omitted its one-time code")
        self.suite.redactions.extend([self.management_code, hashlib.sha256(self.management_code.encode()).hexdigest()])
        self.authorization_id = created["authorization"]["id"]
        self.suite.details["scopedAuthorization"] = {"id": self.authorization_id, "mcpIds": ["z-fast"],
                                                     "permissions": ["deploy"], "survivedRestart": False}
        self.assert_authorization_metadata()
        self.initialize_management()
        tools = self.management_request("tools/list", {})
        names = {tool["name"] for tool in tools["tools"]}
        require({"list_mcps", "list_repositories", "list_builds", "list_deployments", "deploy_mcp"} <= names,
                "Management MCP omitted expected read or deploy tools")
        require("publish_tools" not in names and names <= {"list_mcps", "list_repositories", "list_builds", "list_deployments",
                "read_build_log", "read_deployment_log", "build_mcp", "deploy_mcp", "create_pipeline", "retry_deployment", "rollback_deployment"},
                "Management MCP advertised an ungranted or generic management tool")
        self.assert_management_scope()
        self.management_tool("publish_tools", {"publicationId": "acceptance"}, denied=True)
        self.management_tool("deploy_mcp", {"repoId": "unassigned-repo", "mcpId": "unassigned-mcp", "tag": "unknown-tag"}, denied=True)
        require(self.mcp_api.request("GET", "/api/servers", headers={"Authorization": "Bearer " + self.management_code})[0] == 403,
                "Model credential was accepted as Console admission")
        self.api.call("PUT", "/api/authorization-codes/" + self.authorization_id, {"enabled": False})
        self.management_request("tools/list", {}, expected=401)
        self.api.call("PUT", "/api/authorization-codes/" + self.authorization_id, {"enabled": True})
        self.assert_management_scope()
        self.assert_authorization_metadata()

    def restart(self):
        previous_version = self.echo()["version"]
        require(self.management_code is not None, "Scoped code must be created before restart acceptance")
        self.stop("manager")
        self.start("manager")
        wait_for("restarted Manager health", lambda: self.api.call("GET", "/health", timeout=2), timeout=30)
        mode = wait_for("trusted Console access after restart", lambda: self.api.call("GET", "/api/settings/mode"), timeout=15)
        require(mode["mode"] == "local" and not list(self.api.cookie_jar), "Trusted Console access changed after restart")
        wait_for("sources recovered after restart", lambda: all(self.server(name) for name in self.manifests), timeout=35)
        require(self.echo()["version"] == previous_version, "Restart restored obsolete source content")
        self.initialize_management()
        self.assert_management_scope()
        self.assert_authorization_metadata()
        self.suite.details["scopedAuthorization"]["survivedRestart"] = True

    def stop(self, role):
        process = self.processes.pop(role, None)
        if process is None:
            return
        try:
            os.killpg(process.pid, signal.SIGTERM)
        except ProcessLookupError:
            return
        try:
            process.wait(timeout=15)
        except subprocess.TimeoutExpired:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait(timeout=5)

    def owned_fixtures(self):
        result = []
        for process in Path("/proc").iterdir():
            if not process.name.isdigit():
                continue
            try:
                command = (process / "cmdline").read_bytes().split(b"\0")[0].decode()
                if command == str(self.bins / "fixture") and Path(os.readlink(process / "cwd")).resolve().is_relative_to(self.root):
                    result.append(int(process.name))
            except (OSError, UnicodeError):
                pass
        return result

    def close(self):
        self.stop("manager")
        self.stop("gateway")
        for pid in self.owned_fixtures():
            try:
                os.kill(pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        wait_for("all owned fixture processes stop", lambda: not self.owned_fixtures(), timeout=5)
        for log in self.logs:
            log.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo-root", type=Path, required=True)
    parser.add_argument("--run-root", type=Path, required=True)
    parser.add_argument("--bin-dir", type=Path, required=True)
    parser.add_argument("--report", type=Path, required=True)
    args = parser.parse_args()
    suite = Suite("native-local", args.report)
    runner = LocalAcceptance(args, suite)
    failed = False
    try:
        for label, action in [
            ("prepare isolated source and state directories", runner.prepare),
            ("start Manager and Gateway without Docker", runner.start_services),
            ("verify trusted Console entrypoint and local mode without an account", runner.setup),
        ]:
            suite.step(label, action)
        for label, action in [
            ("publish each ready local source independently", runner.incremental_start),
            ("discover and preview local Skills without enabling Git hosting", runner.skills),
            ("call tool, resource, prompt and official SDK route", runner.capabilities),
            ("register and replace an external route through both Manager entry points", runner.register_external_route),
            ("reload changed source with a new process", runner.reload),
            ("retain the usable process after invalid manifest and recover", runner.invalid_manifest),
            ("discover an additional source without platform restart", runner.add_third),
            ("reload a configured custom version.txt source file", runner.custom_watch),
            ("validate, publish and call a tool publication", runner.publication),
            ("collect real success and error requests with public metrics closed", runner.observations),
            ("enforce trusted Console admission and real scoped management MCP codes", runner.permissions),
            ("restore scoped authorization code and sources after Manager restart", runner.restart),
        ]:
            try:
                suite.step(label, action)
            except Exception:
                # Preserve the failure while exercising the remaining real APIs.
                failed = True
        suite.details["completed"] = True
    except Exception:
        failed = True
    finally:
        try:
            suite.step("stop all isolated processes", runner.close)
        except Exception:
            failed = True
        suite.write()
    return 1 if failed else 0


if __name__ == "__main__":
    raise SystemExit(main())
