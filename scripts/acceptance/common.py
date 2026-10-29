"""Small standard-library helpers for real, isolated platform acceptance runs."""

from __future__ import annotations

import http.cookiejar
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import time
from datetime import datetime, timezone
import urllib.error
import urllib.request


class AcceptanceError(RuntimeError):
    pass


_selected_ports: set[int] = set()


def free_port() -> int:
    for _ in range(20):
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            port = listener.getsockname()[1]
        if port not in _selected_ports:
            _selected_ports.add(port)
            return port
    raise AcceptanceError("Could not allocate a distinct test port")


def clean_environment(overrides: dict[str, str]) -> dict[str, str]:
    names = ("PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR", "GOCACHE", "GOMODCACHE", "GOPATH")
    environment = {name: os.environ[name] for name in names if name in os.environ}
    environment.update({key: str(value) for key, value in overrides.items()})
    return environment


def wait_for(label, callback, timeout=30, interval=.2):
    deadline = time.monotonic() + timeout
    last_error = None
    while time.monotonic() < deadline:
        try:
            value = callback()
            if value:
                return value
        except Exception as error:
            last_error = str(error)
        time.sleep(interval)
    detail = f": {last_error}" if last_error else ""
    raise AcceptanceError(f"Timed out waiting for {label}{detail}")


class ApiClient:
    def __init__(self, base_url, console_token="", cookie_jar=None):
        self.base_url = base_url.rstrip("/")
        self.console_token = console_token
        self.cookie_jar = cookie_jar or http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(self.cookie_jar),
        )

    def request(self, method, path, body=None, headers=None, timeout=30):
        supplied = {"Accept": "application/json", "Origin": self.base_url}
        if self.console_token:
            supplied["X-MCP-Console-Token"] = self.console_token
        supplied.update(headers or {})
        data = None
        if body is not None:
            supplied["Content-Type"] = "application/json"
            data = json.dumps(body).encode()
        request = urllib.request.Request(self.base_url + path, data=data, method=method, headers=supplied)
        try:
            response = self.opener.open(request, timeout=timeout)
        except urllib.error.HTTPError as response_error:
            response = response_error
        with response:
            raw = response.read()
            try:
                payload = json.loads(raw) if raw else None
            except (ValueError, UnicodeDecodeError):
                payload = raw.decode("utf-8", errors="replace")
            return response.status, payload

    def call(self, method, path, body=None, expected=200, timeout=30):
        status, payload = self.request(method, path, body, timeout=timeout)
        allowed = expected if isinstance(expected, (tuple, list, set)) else (expected,)
        if status not in allowed:
            message = payload.get("error", "") if isinstance(payload, dict) else str(payload)[:300]
            raise AcceptanceError(f"{method} {path} returned HTTP {status}, expected {allowed}: {message}")
        return payload


def decode_echo(result):
    if isinstance(result, dict) and "result" in result:
        result = result["result"]
    if isinstance(result, dict) and isinstance(result.get("structuredContent"), dict):
        return result["structuredContent"]
    for block in result.get("content", []) if isinstance(result, dict) else []:
        if block.get("type") == "text":
            try:
                return json.loads(block["text"])
            except (KeyError, ValueError):
                pass
    raise AcceptanceError("Fixture response did not contain a structured echo result")


class Suite:
    def __init__(self, name, report_path):
        self.name = name
        self.report_path = Path(report_path)
        self.started_at = datetime.now(timezone.utc).isoformat()
        self.steps = []
        self.details = {}
        self.redactions = []

    def step(self, name, action):
        started = time.monotonic()
        try:
            value = action()
            if value is False:
                raise AcceptanceError("Acceptance assertion returned false")
        except Exception as error:
            message = str(error)
            for secret in self.redactions:
                if secret:
                    message = message.replace(secret, "[redacted]")
            self.steps.append({"name": name, "status": "failed", "seconds": round(time.monotonic() - started, 3), "error": message[:1500]})
            print(f"FAIL {self.name}: {name}: {message[:1500]}", flush=True)
            self.write()
            raise
        self.steps.append({"name": name, "status": "passed", "seconds": round(time.monotonic() - started, 3)})
        print(f"PASS {self.name}: {name}", flush=True)
        self.write()
        return value

    def write(self):
        self.report_path.parent.mkdir(parents=True, exist_ok=True)
        payload = {"scenario": self.name, "startedAt": self.started_at,
                   "updatedAt": datetime.now(timezone.utc).isoformat(),
                   "passed": self.details.get("completed") is True and bool(self.steps) and all(step["status"] == "passed" for step in self.steps),
                   "steps": self.steps, "details": self.details}
        self.report_path.write_text(json.dumps(payload, indent=2, ensure_ascii=False) + "\n")


class DockerCLI:
    """Prefer the local Linux daemon; fall back to Desktop's Windows CLI in WSL."""
    def __init__(self):
        self.executable = shutil.which("docker")
        probe = None
        if self.executable:
            probe = subprocess.run([self.executable, "version", "--format", "{{.Server.Version}}"], capture_output=True, text=True, timeout=15)
        if probe is None or probe.returncode:
            candidate = shutil.which("docker.exe")
            if not candidate or not Path(candidate).is_file():
                raise AcceptanceError("No reachable Docker daemon; start Docker Desktop and enable its CLI")
            self.executable = candidate
            self.run(["version", "--format", "{{.Server.Version}}"])
        self.windows = self.executable.lower().endswith(".exe")

    def path(self, path):
        path = str(Path(path).resolve())
        if not self.windows:
            return path
        return subprocess.check_output(["wslpath", "-w", path], text=True).strip()

    def run(self, arguments, *, timeout=120, check=True, stdin=None):
        result = subprocess.run([self.executable, *map(str, arguments)], input=stdin,
                                capture_output=True, text=True, timeout=timeout)
        if check and result.returncode:
            # Commands carry only owned fixture values. Do not include their
            # complete argv: compose env-file arguments can lead to credentials.
            raise AcceptanceError(f"Docker command failed ({result.returncode}): {result.stderr[-1500:]}")
        return result

    def compose(self, project, base, overlay, env_file, arguments, **kwargs):
        return self.run(["compose", "-p", project, "--env-file", self.path(env_file),
                         "-f", self.path(base), "-f", self.path(overlay), *arguments], **kwargs)
