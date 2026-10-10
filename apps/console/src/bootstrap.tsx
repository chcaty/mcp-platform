import React from "react";
import { createRoot } from "react-dom/client";
import App from "./main";
import { PlatformAuthProvider } from "./platform-auth";

createRoot(document.getElementById("root")!).render(<React.StrictMode><PlatformAuthProvider><App /></PlatformAuthProvider></React.StrictMode>);
