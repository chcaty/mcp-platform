"""Real Git/build/deploy acceptance using an isolated Compose project."""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import time
from urllib.parse import urlencode

from common import AcceptanceError, ApiClient, DockerCLI, Suite, decode_echo, free_port, wait_for


class DockerAcceptance:
    def __init__(self, args):
        self.args = args
        self.root = Path(args.repo_root).resolve()
        self.run = Path(args.run_root).resolve()
        self.bin_dir = Path(args.bin_dir).resolve()
        self.run.mkdir(parents=True, exist_ok=True)
        self.suite = Suite("docker-git", args.report)
        self.docker = DockerCLI()
        self.suffix = args.image_tag.rsplit("-", 1)[-1]
        self.project = "mcp-acpt-" + self.suffix
        self.network = self.project + "-internal"
        self.repo_id = "acpt-repo-" + self.suffix
        self.mcp_id = "acpt-echo-" + self.suffix
        self.main_id = self.mcp_id + "-main"
        self.pipeline_id = self.mcp_id + "-pipeline"
        self.owned_deployments = {self.main_id, self.pipeline_id}
        self.registry_port, self.manager_port, self.gateway_port = free_port(), free_port(), free_port()
        self.registry_url = f"http://127.0.0.1:{self.registry_port}"
        self.manager_url = f"http://127.0.0.1:{self.manager_port}"
        self.gateway_url = f"http://127.0.0.1:{self.gateway_port}"
        self.repo = self.run / "repository"
        self.base = self.root / "deploy/docker/compose.yaml"
        self.overlay = self.run / "compose.acceptance.yaml"
        self.env_file = self.run / "compose.env"
        self.control_token, self.internal_token = (secrets.token_hex(24) for _ in range(2))
        self.console_token = ""
        self.suite.redactions = [self.control_token, self.internal_token]
        self.api = ApiClient(self.manager_url)
        self.platform_started = False
        self.infra_started = False
        self.resources_admitted = False
        self.log_streams = {}
        self.suite.details.update({"project": self.project, "network": self.network,
                                   "registry": self.registry_url, "manager": self.manager_url,
                                   "gateway": self.gateway_url, "imageTag": args.image_tag, "completed": False})
        owner = self.run / ".acceptance-owner"
        if owner.exists():
            if owner.read_text().strip() != self.project:
                raise AcceptanceError("run-root belongs to a different acceptance project")
        elif any(child.name != "hold-ui" for child in self.run.iterdir()):
            raise AcceptanceError("Refusing to overwrite a nonempty unowned run-root")
        owner.write_text(self.project)

    def compose(self, arguments, timeout=120, check=True):
        return self.docker.compose(self.project, self.base, self.overlay, self.env_file,
                                   arguments, timeout=timeout, check=check)

    def prepare(self):
        existing = self.docker.run(["ps", "-a", "--quiet", "--filter", "label=com.docker.compose.project=" + self.project])
        if existing.stdout.strip():
            raise AcceptanceError("Refusing to reuse an existing Compose project's containers")
        for deployment_id in self.owned_deployments:
            inspected = self.docker.run(["container", "inspect", "mcp-" + deployment_id], check=False)
            if inspected.returncode == 0:
                raise AcceptanceError("Refusing to reuse an existing planned deployment container")
            if not any(message in inspected.stderr.lower() for message in ("no such container", "no such object")):
                raise AcceptanceError("Could not establish that planned deployment container names are unused")
        # Cleanup is authorized only after the complete name-conflict check.
        # A refused invocation must never tear down the environment it found.
        self.resources_admitted = True
        probe_name = self.project + "-socket-group"
        result = self.docker.run(["run", "--rm", "--name", probe_name, "--entrypoint", "stat",
                                  "--mount", "type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock,readonly",
                                  "registry:2", "-c", "%g", "/var/run/docker.sock"])
        docker_gid = result.stdout.strip()
        if not docker_gid.isdigit():
            raise AcceptanceError("Docker socket group probe did not return a numeric group")
        self.suite.details["dockerSocketGroup"] = docker_gid
        env = {"IMAGE_PREFIX": "mcp-acceptance", "IMAGE_TAG": self.args.image_tag,
               "GATEWAY_CONTROL_TOKEN": self.control_token, "INTERNAL_SERVICE_TOKEN": self.internal_token,
               "MANAGER_CONSOLE_TOKEN": "", "GATEWAY_DOWNLOAD_SECRET": self.internal_token,
               "DOCKER_GID": docker_gid, "AUTH_MODE": "none", "DEV_AUTH": "false",
               "PLATFORM_HOSTING_MODE": "git", "DATA_BACKEND": "json",
               "GATEWAY_PUBLIC_BASE_URL": self.gateway_url, "GATEWAY_METRICS_ENABLED": "false",
               "IMAGE_NAMESPACE": f"127.0.0.1:{self.registry_port}/acceptance",
               "CONSOLE_PORT": str(self.manager_port), "GATEWAY_HOST_PORT": str(self.gateway_port),
               "REGISTRY_PORT": str(self.registry_port)}
        self.env_file.write_text("\n".join(key + "=" + value for key, value in env.items()) + "\n")
        self.env_file.chmod(0o600)
        config = self.run / "buildkitd.toml"
        config.write_text(f'[registry."127.0.0.1:{self.registry_port}"]\n  http = true\n')
        self.repo.mkdir(exist_ok=True)
        proxy_exceptions = "localhost,127.0.0.1,registry,buildkitd,manager-go,gateway-go,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
        manager_env = {"BUILDKIT_ADDRESS": "tcp://registry:1234", "MCP_INTERNAL_NETWORK": self.network,
                       "MCP_DEPLOY_HEALTH_TIMEOUT_MS": "5000", "MCP_BUILD_TIMEOUT_MS": "45000",
                       "MCP_BUILD_PUSH_RETRIES": "0", "NO_PROXY": proxy_exceptions, "no_proxy": proxy_exceptions}
        self.overlay.write_text(f"""services:
  registry:
    environment: {{REGISTRY_HTTP_ADDR: "0.0.0.0:{self.registry_port}"}}
    ports: !override ["127.0.0.1:{self.registry_port}:{self.registry_port}"]
    healthcheck:
      test: [CMD, wget, -q, --spider, "http://127.0.0.1:{self.registry_port}/v2/"]
      interval: 1s
      timeout: 2s
      start_period: 0s
      retries: 20
  buildkitd:
    networks: !reset []
    network_mode: service:registry
    command: [--addr, "tcp://0.0.0.0:1234", --config, /etc/buildkit/buildkitd.toml]
    volumes:
      - {json.dumps(self.docker.path(config) + ':/etc/buildkit/buildkitd.toml:ro')}
  manager-go:
    environment: {json.dumps(manager_env)}
    volumes:
      - {json.dumps(self.docker.path(self.repo) + ':/acceptance/source:ro')}
    ports: !override ["127.0.0.1:{self.manager_port}:8080"]
  gateway-go:
    ports: !override ["127.0.0.1:{self.gateway_port}:8090"]
networks:
  mcp-internal:
    name: {self.network}
""")
        self.compose(["config", "--quiet"])

    def start_infrastructure(self):
        self.compose(["up", "-d", "registry", "buildkitd"])
        self.infra_started = True
        wait_for("registry through WSL localhost", lambda: ApiClient(self.registry_url).request("GET", "/v2/")[0] == 200, timeout=30)
        wait_for("BuildKit workers", lambda: self.compose(["exec", "-T", "buildkitd", "buildctl", "--addr", "tcp://127.0.0.1:1234", "debug", "workers"], timeout=10, check=False).returncode == 0, timeout=30)
        self.suite.details["localhostRegistryReachable"] = True

    def prepare_repository(self):
        fixture = self.bin_dir / "fixture"
        wait_for("compiled fixture", lambda: fixture.is_file(), timeout=180)
        shutil.copyfile(fixture, self.repo / "mcp")
        (self.repo / "mcp").chmod(0o755)
        self.git("init", "-b", "master")
        self.git("config", "user.name", "MCP Acceptance Fixture")
        self.git("config", "user.email", "acceptance@example.invalid")
        self.write_source("v1", "v1")
        self.git("add", ".")
        self.git("update-index", "--chmod=+x", "mcp")
        self.git("commit", "--allow-empty", "-m", "Fixture version one")
        self.commit1 = self.git("rev-parse", "HEAD").strip()

    def git(self, *arguments):
        result = subprocess.run(["git", "-C", str(self.repo), *arguments], capture_output=True, text=True, timeout=30)
        if result.returncode:
            raise AcceptanceError("Fixture Git command failed: " + result.stderr[-500:])
        return result.stdout

    def write_source(self, version, marker, *, delay=0, sleep_build=False, bad_build=False):
        (self.repo / "version.txt").write_text(version + "\n")
        manifest = {"id": self.mcp_id, "displayName": "Docker acceptance echo",
                    "runtime": {"port": 8080, "healthPath": "/health", "mcpPath": "/mcp",
                                "env": {"FIXTURE_MARKER": marker, "FIXTURE_START_DELAY_MS": str(delay)}}}
        # JSON is valid YAML and avoids introducing a YAML dependency in this runner.
        (self.repo / "mcp.yaml").write_text(json.dumps(manifest, indent=2) + "\n")
        dockerfile = "FROM scratch\nCOPY mcp /mcp\nCOPY version.txt /version.txt\n"
        if sleep_build:
            dockerfile += 'RUN ["/mcp", "-sleep", "20s"]\n'
        if bad_build:
            dockerfile += 'RUN ["/mcp", "-acceptance-invalid-flag"]\n'
        dockerfile += 'ENTRYPOINT ["/mcp"]\n'
        (self.repo / "Dockerfile").write_text(dockerfile)

    def new_commit(self, version, marker, **kwargs):
        self.write_source(version, marker, **kwargs)
        self.git("add", ".")
        self.git("commit", "-m", "Fixture " + version)
        commit = self.git("rev-parse", "HEAD").strip()
        self.api.call("POST", f"/api/repositories/{self.repo_id}/sync", {})
        return commit

    def start_platform(self):
        images = [f"mcp-acceptance/{role}:{self.args.image_tag}" for role in ("manager-go", "gateway-go")]
        wait_for("production Dockerfile images", lambda: all(self.docker.run(["image", "inspect", image], check=False).returncode == 0 for image in images), timeout=900, interval=2)
        self.suite.details["platformImages"] = []
        for image in images:
            inspected = json.loads(self.docker.run(["image", "inspect", image]).stdout)[0]
            self.suite.details["platformImages"].append({"name": image, "id": inspected["Id"],
                                                          "descriptor": inspected.get("Descriptor", {}).get("digest"),
                                                          "created": inspected.get("Created")})
        self.compose(["up", "-d", "--no-build", "manager-go", "gateway-go"])
        self.platform_started = True
        wait_for("Docker Manager health", lambda: self.api.request("GET", "/health")[0] == 200, timeout=90)
        wait_for("Docker Gateway readiness", lambda: ApiClient(self.gateway_url).request("GET", "/health/ready")[0] == 200, timeout=60)
        if list(self.api.cookie_jar):
            raise AcceptanceError("Private Console entrypoint unexpectedly established a login session")
        mode = self.api.call("GET", "/api/settings/mode")
        if mode.get("hostingMode", mode.get("mode")) != "git":
            raise AcceptanceError("Docker platform did not start in Git hosting mode")
        self.suite.details["mode"] = "git"
        print(f"READY docker-git UI: {self.manager_url}; repository={self.repo_id}; MCP={self.mcp_id}", flush=True)

    def register_repository(self):
        self.api.call("PUT", f"/api/repositories/{self.repo_id}", {"url": "file:///acceptance/source",
                      "auth": "https-token", "ref": "master", "enabled": True})
        view = self.api.call("POST", f"/api/repositories/{self.repo_id}/sync", {})
        checkout = view.get("checkout", {})
        if checkout.get("commit") != self.commit1 or checkout.get("issues"):
            raise AcceptanceError("Repository did not scan the exact fixture commit cleanly")
        if not any(mcp.get("id") == self.mcp_id for mcp in checkout.get("mcps", [])):
            raise AcceptanceError("Fixture MCP is missing from the repository checkout")

    def build(self, commit):
        job = self.api.call("POST", "/api/builds", {"repoId": self.repo_id, "mcpId": self.mcp_id, "ref": commit})
        done = self.wait_job("builds", job["id"], capture_logs=True)
        self.assert_log_complete(job["id"], "[build] digest " + done["digest"])
        return done

    def read_log_stream(self, job_id):
        stream = self.log_streams.setdefault(job_id, {"cursor": {"byteOffset": 0}, "lines": [], "pages": 0})
        for _ in range(100):
            previous = stream["cursor"]
            page = self.api.call("GET", f"/api/builds/{job_id}/log?" + urlencode({"lines": 3, **previous}))
            if page.get("reset"):
                raise AcceptanceError("Append-only build log unexpectedly reset its cursor")
            cursor, lines = page["cursor"], page["lines"]
            consumed = cursor["byteOffset"] - previous["byteOffset"]
            if consumed < 0 or consumed > 65537:
                raise AcceptanceError("Log cursor moved backwards or exceeded the byte page limit")
            if lines and page.get("continued"):
                if not stream["lines"]:
                    raise AcceptanceError("Log fragment continued without its preceding text")
                if page.get("trimPreviousCR"):
                    stream["lines"][-1] = stream["lines"][-1].removesuffix("\r")
                stream["lines"][-1] += lines[0]
                lines = lines[1:]
            stream["lines"].extend(lines)
            stream["cursor"] = cursor
            stream["pages"] += 1
            if not page["hasMore"]:
                return stream
            if not consumed:
                raise AcceptanceError("Log page advertised more content without advancing")
        raise AcceptanceError("Fixture log unexpectedly exceeded the bounded page budget")

    def assert_log_complete(self, job_id, final_message):
        stream = self.read_log_stream(job_id)
        complete = self.api.call("GET", f"/api/builds/{job_id}/log?offset=0&lines=1000")
        if complete["total"] != len(stream["lines"]) or complete["lines"] != stream["lines"]:
            raise AcceptanceError("Incremental byte-cursor log lost or repeated text compared with the full log")
        if not any(final_message in line for line in complete["lines"]):
            raise AcceptanceError("Terminal build state became visible without its final log message")
        if getattr(getattr(self, "args", None), "require_build_header_newline", False):
            headers = [line for line in complete["lines"] if line.startswith("[build] buildkit solve ")]
            if len(headers) != 1 or not headers[0].endswith(" on tcp://registry:1234") or not any(line.startswith("#1 ") for line in complete["lines"]):
                raise AcceptanceError("BuildKit solve header and first progress event are not separate log lines")
            self.suite.details["buildHeaderNewlineVerified"] = True
        before = list(stream["lines"])
        self.read_log_stream(job_id)
        if stream["lines"] != before:
            raise AcceptanceError("Reading at EOF duplicated completed build log text")
        evidence = {"jobId": job_id, "lines": len(before), "byteOffset": stream["cursor"]["byteOffset"],
                    "pages": stream["pages"], "observedWhileRunning": stream.get("live", False)}
        self.suite.details.setdefault("buildLogs", []).append(evidence)
        (self.run / ("build-" + job_id + ".log")).write_text("\n".join(before) + "\n")

    def wait_job(self, kind, job_id, *, expected="done", timeout=100, capture_logs=False):
        def finished():
            record = self.api.call("GET", f"/api/{kind}/{job_id}")
            if capture_logs:
                stream = self.read_log_stream(job_id)
                if record.get("phase") not in ("done", "failed", "canceled") and stream["lines"]:
                    stream["live"] = True
            if record.get("phase") in ("done", "failed", "canceled"):
                if record["phase"] != expected:
                    raise AcceptanceError(f"{kind}/{job_id} finished {record['phase']}: {record.get('error', '')}")
                return record
            return None
        # Retain terminal errors without retrying them until a timeout obscures the cause.
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            value = finished()
            if value:
                return value
            time.sleep(.25)
        raise AcceptanceError(f"Timed out waiting for {kind}/{job_id}")

    def deploy(self, job, target=None):
        target = target or self.main_id
        self.owned_deployments.add(target)
        deployment = self.api.call("POST", "/api/deployments", {"repoId": self.repo_id,
                                   "mcpId": self.mcp_id, "tag": job["tag"], "id": target}, timeout=45)
        return deployment

    def echo(self, version, target=None):
        target = target or self.main_id
        result = self.api.call("POST", f"/api/playground/{target}/tools/echo/call", {"arguments": {"message": "acceptance-echo"}})
        value = decode_echo(result)
        if value.get("version") != version or value.get("message") != "acceptance-echo":
            raise AcceptanceError(f"Echo version/message mismatch, expected {version}")
        return value

    def build_and_deploy_v1(self):
        self.job1 = self.build(self.commit1)
        if self.job1.get("commit") != self.commit1 or self.job1.get("manifest", {}).get("commit") != self.commit1 or not self.job1.get("digest", "").startswith("sha256:"):
            raise AcceptanceError("Successful build did not retain its fixed source and pushed digest")
        self.deployment1 = self.deploy(self.job1)
        self.suite.details["fixedBuild"] = {"jobId": self.job1["id"], "commit": self.commit1,
                                            "digest": self.job1["digest"], "deploymentId": self.main_id}
        if self.deployment1.get("state") != "healthy" or self.deployment1.get("manifestCommit") != self.commit1:
            raise AcceptanceError("Version one deployment is not healthy at the fixed commit")
        self.echo("v1")
        result = subprocess.run([str(self.bin_dir / "fixture"), "-call-url", self.gateway_url + "/mcp/" + self.main_id,
                                 "-call-tool", "echo", "-message", "sdk-direct"], capture_output=True, text=True, timeout=40)
        if result.returncode:
            raise AcceptanceError("Official SDK direct Gateway call failed: " + result.stderr[-500:])
        if decode_echo(json.loads(result.stdout)["echo"]).get("version") != "v1":
            raise AcceptanceError("Official SDK direct call returned the wrong fixture version")

    def upgrade_and_rollback(self):
        self.commit2 = self.new_commit("v2", "v2")
        self.job2 = self.build(self.commit2)
        deployment = self.deploy(self.job2)
        if deployment.get("state") != "healthy":
            raise AcceptanceError("Version two deployment is not healthy")
        self.echo("v2")
        restored = self.api.call("POST", f"/api/deployments/{self.main_id}/rollback", {}, timeout=45)
        if restored.get("state") != "healthy" or restored.get("manifestCommit") != self.commit1:
            raise AcceptanceError("Rollback did not restore the original runtime revision")
        self.echo("v1")

    def fixed_old_tag(self):
        self.commit3 = self.new_commit("v3-unbuilt", "v3-unbuilt")
        deployment = self.deploy(self.job1)
        if deployment.get("manifestCommit") != self.commit1 or deployment.get("runtime", {}).get("env", {}).get("FIXTURE_MARKER") != "v1" or deployment.get("digest") != self.job1["digest"]:
            raise AcceptanceError("Old tag deployment mixed current source with its original build")
        self.echo("v1")
        before = deployment.get("containerId")
        self.api.call("POST", "/api/deployments", {"repoId": self.repo_id, "mcpId": self.mcp_id,
                      "tag": "missing-acceptance-tag", "id": self.main_id}, expected=400)
        after = self.api.call("GET", f"/api/deployments/{self.main_id}")
        if before != after.get("containerId"):
            raise AcceptanceError("Rejecting an unknown image tag changed the running container")
        self.echo("v1")

    def pipeline_and_publication(self):
        pipeline = self.api.call("POST", "/api/pipelines", {"repoId": self.repo_id, "mcpId": self.mcp_id,
                                 "ref": self.commit2, "id": self.pipeline_id})
        done = self.wait_job("pipelines", pipeline["id"])
        if done.get("ref") != self.commit2 or done.get("deploymentId") != self.pipeline_id:
            raise AcceptanceError("Pipeline lost its selected commit or deployment identity")
        # A pipeline persists its terminal build/deploy record before the settled
        # hook registers the route; observe that asynchronous boundary explicitly.
        observed_done = time.monotonic()
        wait_for("pipeline route registration", lambda: self.echo("v2", done["deploymentId"]), timeout=20)
        self.suite.details["pipeline"] = {"id": pipeline["id"], "deploymentId": done["deploymentId"],
                                           "routeAfterDoneSeconds": round(time.monotonic() - observed_done, 3)}
        self.publication_id = "acpt-pub-" + self.suffix
        self.api.call("POST", "/api/tool-publications", {"id": self.publication_id, "displayName": "Acceptance publication",
                      "enabled": True, "draft": [{"exposedName": "echo_public", "sourceServerId": self.pipeline_id,
                                                   "sourceToolName": "echo"}]}, expected=201)
        if not self.api.call("POST", f"/api/tool-publications/{self.publication_id}/validate", {}).get("valid"):
            raise AcceptanceError("Publication bindings were not valid")
        self.api.call("POST", f"/api/tool-publications/{self.publication_id}/publish", {})
        endpoint = self.gateway_url + "/mcp/publish/" + self.publication_id
        result = subprocess.run([str(self.bin_dir / "fixture"), "-call-url", endpoint, "-call-tool", "echo_public",
                                 "-message", "publication"], capture_output=True, text=True, timeout=40)
        if result.returncode or decode_echo(json.loads(result.stdout)["echo"]).get("version") != "v2":
            raise AcceptanceError("Published tools did not route to their real source MCP")

    def retry_health_gate(self):
        commit = self.new_commit("v4-delayed-health", "v4", delay=9000)
        job = self.build(commit)
        deployment = self.deploy(job)
        if deployment.get("state") != "error":
            raise AcceptanceError("The intentionally delayed service did not fail the first health gate")
        failed_id = deployment.get("containerId")
        healthy = self.api.call("POST", f"/api/deployments/{self.main_id}/retry", {}, timeout=45)
        if healthy.get("state") != "healthy" or healthy.get("manifestCommit") != commit:
            raise AcceptanceError("Retry did not restore the recorded deployment revision")
        if failed_id and healthy.get("containerId") != failed_id:
            raise AcceptanceError("Health-gate retry unexpectedly replaced the same running revision")
        self.echo("v4-delayed-health")

    def cancel_build(self):
        commit = self.new_commit("v5-cancel-build-" + secrets.token_hex(3), "v5", sleep_build=True)
        job = self.api.call("POST", "/api/builds", {"repoId": self.repo_id, "mcpId": self.mcp_id, "ref": commit})
        def solve_running():
            record = self.api.call("GET", "/api/builds/" + job["id"])
            stream = self.read_log_stream(job["id"])
            return record.get("phase") == "building" and any("RUN" in line and '"-sleep"' in line for line in stream["lines"])
        wait_for("real BuildKit sleep execution", solve_running, timeout=30)
        self.read_log_stream(job["id"])["live"] = True
        self.api.call("POST", "/api/builds/" + job["id"] + "/cancel", {})
        self.wait_job("builds", job["id"], expected="canceled", timeout=30, capture_logs=True)
        self.assert_log_complete(job["id"], "[build] canceled")
        self.suite.details["canceledBuildId"] = job["id"]

    def deployment_logs(self):
        path = f"/api/deployments/{self.main_id}/container-log?"
        complete = self.api.call("GET", path + "lines=100")
        if complete.get("missing") or not any("acceptance fixture listening" in line for line in complete["lines"]):
            raise AcceptanceError("Deployment container stdout is missing from its runtime log API")
        origin = self.api.call("GET", f"/api/servers/{self.main_id}/origin")
        origin_deployment = origin.get("deployment", {})
        if origin.get("origin") != "deployment" or origin.get("running") is not True or origin_deployment.get("id") != self.main_id or origin_deployment.get("containerId") != self.deployment1.get("containerId"):
            raise AcceptanceError("Service connection page did not resolve its running deployment and container")
        runtime = self.api.call("GET", f"/api/servers/{self.main_id}/runtime-log?lines=100")
        runtime_deployment = runtime.get("deployment", {})
        if runtime.get("available") is not True or runtime.get("missing") or runtime.get("origin") != "deployment" or runtime_deployment.get("id") != self.main_id or runtime_deployment.get("containerId") != origin_deployment.get("containerId") or runtime.get("lines") != complete["lines"]:
            raise AcceptanceError("Service connection page did not expose the deployment's actual container output")
        beginning = self.api.call("GET", path + urlencode({"lines": 100, "since": "1970-01-01T00:00:00Z"}))
        future = self.api.call("GET", path + urlencode({"lines": 100, "since": "2100-01-01T00:00:00Z"}))
        if beginning["lines"] != complete["lines"] or future["lines"]:
            raise AcceptanceError("Runtime container-log since filter did not preserve its time boundary")
        operation_path = f"/api/deployments/{self.main_id}/log?"
        expected = self.api.call("GET", operation_path + "offset=0&lines=1000")
        cursor, accumulated = {"byteOffset": 0}, []
        for _ in range(100):
            page = self.api.call("GET", operation_path + urlencode({"lines": 2, **cursor}))
            if page.get("reset") or page.get("continued"):
                raise AcceptanceError("Short deployment-operation log unexpectedly reset or split a line")
            accumulated.extend(page["lines"])
            cursor = page["cursor"]
            if not page["hasMore"]:
                break
        if expected["lines"] != accumulated or expected["total"] != len(accumulated):
            raise AcceptanceError("Deployment-operation byte cursor repeated or lost lines")
        self.suite.details["deploymentLogs"] = {"containerLines": len(complete["lines"]),
                                                  "operationLines": len(accumulated), "byteOffset": cursor["byteOffset"],
                                                  "sinceBoundsVerified": True, "serviceOriginVerified": True,
                                                  "serviceRuntimeLogVerified": True}

    def build_failure_logs(self):
        commit = self.new_commit("v6-bad-build", "v6", bad_build=True)
        job = self.api.call("POST", "/api/builds", {"repoId": self.repo_id, "mcpId": self.mcp_id, "ref": commit})
        failed = self.wait_job("builds", job["id"], expected="failed", capture_logs=True)
        if not failed.get("error") or "acceptance-invalid-flag" not in failed["error"]:
            raise AcceptanceError("The intentional Dockerfile failure did not preserve its executable error")
        self.assert_log_complete(job["id"], "acceptance-invalid-flag")
        self.suite.details["failedBuildId"] = job["id"]
        fixed = self.new_commit("v7-fixed-build", "v7")
        self.build(fixed)
        if not any(stream.get("live") for stream in self.log_streams.values()):
            raise AcceptanceError("No incremental build log was observed before a terminal phase")

    def seed_failed_log(self):
        commit = self.new_commit("ui-failed-build", "ui-failed", bad_build=True)
        job = self.api.call("POST", "/api/builds", {"repoId": self.repo_id, "mcpId": self.mcp_id, "ref": commit})
        self.wait_job("builds", job["id"], expected="failed", capture_logs=True)
        self.assert_log_complete(job["id"], "acceptance-invalid-flag")
        self.suite.details["failedBuildId"] = job["id"]

    def hold_for_ui(self):
        marker = self.run / "hold-ui"
        duration = self.args.hold_ui_seconds
        if duration:
            marker.write_text("Remove this owned marker to finish temporary UI acceptance.\n")
        elif marker.is_file():
            duration = 120
        else:
            return
        self.suite.details["uiReady"] = True
        self.suite.write()
        print(f"HOLD docker-git UI: {self.manager_url}; repository={self.repo_id}; root={self.run}; max={duration}s", flush=True)
        deadline = time.monotonic() + duration
        while marker.is_file() and time.monotonic() < deadline:
            time.sleep(1)
        self.suite.details["uiReady"] = False

    def metrics(self):
        self.api.call("POST", f"/api/playground/{self.main_id}/tools/fail/call", {})
        view = self.api.call("GET", "/api/settings/tool-metrics?windowMinutes=15&serverId=" + self.main_id)
        if not view.get("coverage", {}).get("available") or view.get("summary", {}).get("count", 0) < 2 or view["summary"]["error"] < 1:
            raise AcceptanceError("Default private call collection did not observe real success/error calls")
        if not any(call.get("status") == "error" for call in view.get("calls", [])):
            raise AcceptanceError("Recent failed calls are missing")
        if not any(node.get("enabled") and node.get("prometheusEnabled") is False for node in view.get("nodes", [])):
            raise AcceptanceError("Internal statistics still depend on the public scrape switch")
        if ApiClient(self.gateway_url).request("GET", "/metrics")[0] != 404:
            raise AcceptanceError("Public Prometheus endpoint opened unexpectedly")

    def restart_recovery(self):
        self.compose(["restart", "manager-go", "gateway-go"])
        wait_for("Manager after restart", lambda: self.api.request("GET", "/health")[0] == 200, timeout=60)
        wait_for("Gateway after restart", lambda: ApiClient(self.gateway_url).request("GET", "/health/ready")[0] == 200, timeout=60)
        self.api = ApiClient(self.manager_url)
        if list(self.api.cookie_jar):
            raise AcceptanceError("Private Console entrypoint required a session after restart")
        wait_for("deployment state recovery", lambda: self.api.call("GET", f"/api/deployments/{self.main_id}").get("state") == "healthy", timeout=60)
        wait_for("main MCP call after restart", lambda: self.echo("v4-delayed-health"), timeout=60)
        self.echo("v2", self.pipeline_id)
        if self.api.call("GET", f"/api/repositories/{self.repo_id}").get("spec", {}).get("id") != self.repo_id:
            raise AcceptanceError("Repository registration disappeared after restart")
        if not self.api.call("GET", f"/api/tool-publications/{self.publication_id}").get("activeRevision"):
            raise AcceptanceError("Published revision disappeared after restart")

    def cleanup(self):
        if not self.resources_admitted:
            self.suite.details["cleanupSkipped"] = "Docker resource ownership was not admitted"
            self.suite.details["cleanupComplete"] = True
            return
        failures = []
        if self.infra_started:
            try:
                logs = self.compose(["logs", "--no-color"], check=False).stdout
                for value in self.suite.redactions:
                    logs = logs.replace(value, "[redacted]")
                (self.run / "compose.log").write_text(logs)
            except Exception as error:
                failures.append("capture logs: " + str(error))
            for deployment_id in sorted(self.owned_deployments):
                try:
                    self.api.request("DELETE", "/api/deployments/" + deployment_id, timeout=20)
                except Exception:
                    pass  # Direct Engine cleanup below also handles an unavailable Manager.
        for deployment_id in sorted(self.owned_deployments):
            try:
                name = "mcp-" + deployment_id
                inspected = self.docker.run(["inspect", name], check=False)
                if inspected.returncode == 0:
                    payload = json.loads(inspected.stdout)[0]
                    if payload.get("Config", {}).get("Labels", {}).get("mcp-platform.deployment") != "1":
                        raise AcceptanceError("Refusing to remove an unowned deployment container")
                    self.docker.run(["rm", "-f", name])
            except Exception as error:
                failures.append("deployment cleanup: " + str(error))
        if self.infra_started:
            try:
                self.compose(["down", "--volumes", "--remove-orphans"], timeout=90)
            except Exception as error:
                failures.append("Compose cleanup: " + str(error))
        try:
            repository = f"127.0.0.1:{self.registry_port}/acceptance/{self.mcp_id}"
            listed = self.docker.run(["image", "ls", "--quiet", "--filter", "reference=" + repository])
            for image_id in set(listed.stdout.split()):
                inspected = json.loads(self.docker.run(["image", "inspect", image_id]).stdout)[0]
                references = (inspected.get("RepoTags") or []) + (inspected.get("RepoDigests") or [])
                for reference in references:
                    if reference.startswith(repository + ":") or reference.startswith(repository + "@"):
                        # Removing the final tag may also remove its digest
                        # reference, so recheck before deleting the next alias.
                        if self.docker.run(["image", "inspect", reference], check=False).returncode == 0:
                            self.docker.run(["image", "rm", reference])
        except Exception as error:
            failures.append("owned fixture image cleanup: " + str(error))
        self.suite.details["cleanupComplete"] = not failures
        if failures:
            raise AcceptanceError("; ".join(failures))

    def execute(self):
        steps = [("prepare isolated Compose configuration and socket group", self.prepare),
                 ("start registry and BuildKit; verify WSL loopback access", self.start_infrastructure),
                 ("prepare real local Git source", self.prepare_repository),
                 ("start production Dockerfile images and trusted Console without an account", self.start_platform),
                 ("register and synchronize Git repository", self.register_repository),
                 ("fixed commit build, deploy and real SDK calls", self.build_and_deploy_v1),
                 ("deployment operation cursor and container since filters", self.deployment_logs),
                 ("upgrade to a second build and rollback", self.upgrade_and_rollback),
                 ("old tag retains original manifest; bad tag preserves instance", self.fixed_old_tag),
                 ("pipeline and published tools route real calls", self.pipeline_and_publication),
                 ("failed health gate can retry the recorded runtime revision", self.retry_health_gate),
                 ("cancel an active BuildKit solve", self.cancel_build),
                 ("failed build logs and byte-cursor continuation preserve complete output", self.build_failure_logs),
                 ("private observability enabled while public metrics stays off", self.metrics),
                 ("restart preserves trusted Console access, repository, deployments and publication", self.restart_recovery)]
        if self.args.ui_seed_only:
            steps = steps[:7] + [("seed a failed build with real Dockerfile output", self.seed_failed_log),
                                 ("cancel an active BuildKit solve", self.cancel_build)]
        failed = False
        try:
            for name, action in steps:
                self.suite.step(name, action)
            self.suite.details["completed"] = True
            self.hold_for_ui()
        except Exception:
            failed = True
        finally:
            try:
                self.suite.step("clean up only owned Docker resources", self.cleanup)
            except Exception:
                failed = True
            self.suite.write()
        return 1 if failed else 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("repo-root", "run-root", "bin-dir", "report", "image-tag"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--ui-seed-only", action="store_true", help="Seed successful, failed and canceled real jobs for a browser check")
    parser.add_argument("--require-build-header-newline", action="store_true",
                        help="Require BuildKit solve header and first progress event to occupy separate lines")
    parser.add_argument("--hold-ui-seconds", type=int, choices=range(0, 601), default=0,
                        metavar="0..600", help="Retain the isolated platform after checks; remove run-root/hold-ui to finish early")
    args = parser.parse_args()
    return DockerAcceptance(args).execute()


if __name__ == "__main__":
    sys.exit(main())
