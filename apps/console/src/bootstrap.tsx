import React from "react";
import { createRoot } from "react-dom/client";
import App from "./app/console-app";
import { ManagementQueryProvider } from "./app/management-queries";
import { ToastProvider } from "./components/toast";

createRoot(document.getElementById("root")!).render(<React.StrictMode><ManagementQueryProvider><ToastProvider><App /></ToastProvider></ManagementQueryProvider></React.StrictMode>);
