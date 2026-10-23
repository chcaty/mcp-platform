import React from "react";
import { createRoot } from "react-dom/client";
import App from "./app/console-app";
import { PlatformAuthProvider } from "./app/platform-auth";

createRoot(document.getElementById("root")!).render(<React.StrictMode><PlatformAuthProvider><App /></PlatformAuthProvider></React.StrictMode>);
