import "@radix-ui/themes/styles.css";
import "./styles/global.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import App from "./App";
import { SiteProvider } from "./contexts/SiteContext";
import { ToastProvider } from "./contexts/ToastContext";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <SiteProvider>
        <ToastProvider>
          <App />
        </ToastProvider>
      </SiteProvider>
    </BrowserRouter>
  </StrictMode>,
);
