import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
// 与 Linux 控制台保持完全一致的 CSS 级联顺序
import "../../web/src/tasks/tasks.css";
import "../../web/src/settings.css";
import "../../web/src/styles.css";
import "../../web/src/theme.css";
import "../../worker/console/src/node.css";
import "./styles.css";

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>
);
