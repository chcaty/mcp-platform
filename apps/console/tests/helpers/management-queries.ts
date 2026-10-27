import React, { type ReactNode } from "react";
import { notifyManager } from "@tanstack/react-query";
import { ManagementQueryProvider } from "../../src/app/management-queries";

// Make Query's external-store notifications observable inside React act(),
// including suites that use fake timers for long-running operations.
notifyManager.setScheduler((callback) => queueMicrotask(callback));

export function managementQueries(children: ReactNode, scope = "test-platform-admin") {
  return React.createElement(ManagementQueryProvider, { scope, children });
}
