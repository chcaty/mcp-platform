import React from "react";
import { createRoot } from "react-dom/client";
import App from "./app/console-app";
import { PlatformAuthProvider } from "./app/platform-auth";
import { ToastProvider } from "./components/toast";

createRoot(document.getElementById("root")!).render(<React.StrictMode><PlatformAuthProvider><ToastProvider><App /></ToastProvider></PlatformAuthProvider></React.StrictMode>);
