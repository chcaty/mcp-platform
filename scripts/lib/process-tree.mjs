import { spawn } from "node:child_process";

// POSIX process groups let us stop wrappers and their children together.
// Windows uses taskkill /T while the wrapper is still alive.
/**
 * @param {string} command
 * @param {string[]} args
 * @param {import("node:child_process").SpawnOptions} options
 */
export function spawnManagedProcess(command, args, options = {}) {
  return spawn(command, args, {
    ...options,
    detached: process.platform !== "win32",
    windowsHide: true,
  });
}

/** @param {import("node:child_process").ChildProcess} child */
export async function stopProcessTree(child) {
  if (!child.pid) return;

  if (process.platform === "win32") {
    if (child.exitCode !== null || child.signalCode !== null) return;
    await new Promise((resolve, reject) => {
      const killer = spawn("taskkill", ["/PID", String(child.pid), "/T", "/F"], {
        stdio: "ignore",
        windowsHide: true,
      });
      killer.once("error", reject);
      killer.once("exit", (code) => {
        // The console Ctrl+C may terminate the managed child before taskkill
        // reaches it. In that race taskkill returns 128 although shutdown has
        // already succeeded.
        if (code === 0 || child.exitCode !== null || child.signalCode !== null) resolve();
        else reject(new Error(`Unable to stop process tree ${child.pid}: taskkill exited with ${code}`));
      });
    });
    if (child.exitCode === null && child.signalCode === null) {
      await new Promise((resolve) => child.once("exit", resolve));
    }
    return;
  }

  // A process group can outlive its leader (for example an exited watcher).
  // Its remaining members still belong to this launcher and must be stopped.
  const signalGroup = (signal) => {
    try {
      process.kill(-child.pid, signal);
      return true;
    } catch (error) {
      if (error.code === "ESRCH") return false;
      throw error;
    }
  };
  if (!signalGroup("SIGTERM")) return;
  const deadline = Date.now() + 3_000;
  while (signalGroup(0)) {
    if (Date.now() >= deadline) {
      signalGroup("SIGKILL");
      break;
    }
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  if (child.exitCode === null && child.signalCode === null) {
    await new Promise((resolve) => child.once("exit", resolve));
  }
}
