// Preserve the internal signing command used by the existing workflow.
process.argv.splice(2, 0, "internal");
await import("./sign-update.mjs");
