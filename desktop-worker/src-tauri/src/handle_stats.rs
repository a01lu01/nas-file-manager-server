//! Constant-space diagnostics, also sampled while the window is in the tray.
//! Never open a process or expose a PID, command line, path, or raw handle.
use serde::Serialize;
use std::time::Instant;

#[derive(Clone, Serialize)]
pub struct Trend {
    #[serde(skip)]
    start: Instant,
    first: u32,
    latest: u32,
    peak: u32,
    samples: u64,
    elapsed_seconds: u64,
}

#[derive(Default, Clone, Serialize)]
pub struct HandleStats {
    desktop: Option<Trend>,
    worker: Option<Trend>,
}

fn update(slot: &mut Option<Trend>, now: Instant, value: Option<u32>) {
    let Some(count) = value else { return };
    let trend = slot.get_or_insert(Trend {
        start: now,
        first: count,
        latest: count,
        peak: count,
        samples: 0,
        elapsed_seconds: 0,
    });
    trend.latest = count;
    trend.peak = trend.peak.max(count);
    trend.samples = trend.samples.saturating_add(1);
    trend.elapsed_seconds = now.saturating_duration_since(trend.start).as_secs();
}

impl HandleStats {
    pub fn new_worker(&mut self) {
        self.worker = None;
    }

    #[cfg(windows)]
    pub fn sample(&mut self, worker: Option<&tokio::process::Child>) {
        #[link(name = "kernel32")]
        extern "system" {
            fn GetProcessHandleCount(process: isize, count: *mut u32) -> i32;
        }
        fn count(process: isize) -> Option<u32> {
            let mut value = 0;
            // Borrowed from the current process (-1) or from the locked child.
            (unsafe { GetProcessHandleCount(process, &mut value) } != 0).then_some(value)
        }
        let now = Instant::now();
        update(&mut self.desktop, now, count(-1));
        let sidecar = worker
            .and_then(|child| child.raw_handle())
            .and_then(|h| count(h as isize));
        update(&mut self.worker, now, sidecar);
    }
}

#[test]
fn bounded_summary_survives_missed_samples_and_resets_only_the_new_child() {
    let mut stats = HandleStats::default();
    let now = Instant::now();
    update(&mut stats.desktop, now, Some(40));
    update(&mut stats.worker, now, Some(70));
    update(&mut stats.worker, now, None);
    update(&mut stats.worker, now, Some(112));
    update(
        &mut stats.worker,
        now + std::time::Duration::from_secs(60),
        Some(71),
    );
    let snapshot = serde_json::to_value(&stats).unwrap();
    assert_eq!(
        snapshot["worker"],
        serde_json::json!({
            "first":70, "peak":112, "latest":71, "samples":3, "elapsed_seconds":60
        })
    );
    stats.new_worker();
    assert!(stats.worker.is_none());
    assert_eq!(stats.desktop.unwrap().latest, 40);
}
