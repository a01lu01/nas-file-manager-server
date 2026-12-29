// Embedded only in the Windows handle test. No UI, navigation, or user data.
(async () => {
  const invoke = window.__TAURI_INTERNALS__.invoke;
  try {
    for (const mode of ["status", "logs", "both", "combined"]) {
      let known = null;
      for (let group = 0; group <= 4; group++) {
        for (let i = 0; i < (group ? 256 : 32); i++) {
          if (mode === "combined") {
            const snap = await invoke("runtime_snapshot", { known });
            if (!snap.status.worker?.version || !snap.handles?.desktop?.latest ||
                !snap.handles?.worker?.latest || (known === null ? !snap.logs?.length : snap.logs !== null))
              throw new Error("Missing handle readings or log cursor mismatch");
            known = snap.log_revision;
            continue;
          }
          const [status, logs] = await Promise.all([
            mode === "logs" ? null : invoke("get_status"),
            mode === "status" ? null : invoke("get_logs")
          ]);
          if (mode !== "logs" && !status?.worker?.version) throw new Error("Missing status");
          if (mode !== "status" && !logs?.length) throw new Error("Missing logs");
        }
        await invoke("measure_handles", { mode, group });
      }
    }
    await invoke("measure_handles", { mode: "done", group: 0 });
  } catch {
    await invoke("measure_handles", { mode: "error", group: 0 });
  }
})();
