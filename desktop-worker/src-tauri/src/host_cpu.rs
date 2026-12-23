/// 低开销主机 CPU 累计时钟采集模块。
/// macOS 端直接调用 Mach `host_statistics(HOST_CPU_LOAD_INFO)`（零子进程、微秒级开销），
/// 并由 SidecarManager 定期通过回环 IPC 注入 Go Worker；
/// Windows / Linux 端已由 Go Worker 原生采集，此处返回 None。

#[cfg(target_os = "macos")]
mod imp {
    use std::sync::OnceLock;

    const HOST_CPU_LOAD_INFO: i32 = 3;
    const HOST_CPU_LOAD_INFO_COUNT: u32 = 4;
    const KERN_SUCCESS: i32 = 0;

    extern "C" {
        fn mach_host_self() -> u32;
        fn host_statistics(
            host_priv: u32,
            flavor: i32,
            host_info_out: *mut u32,
            host_info_out_cnt: *mut u32,
        ) -> i32;
    }

    fn cached_host_port() -> u32 {
        static HOST_PORT: OnceLock<u32> = OnceLock::new();
        *HOST_PORT.get_or_init(|| unsafe { mach_host_self() })
    }

    pub fn sample_cpu_ticks() -> Option<(u64, u64)> {
        let mut ticks = [0u32; 4]; // [USER, SYSTEM, IDLE, NICE]
        let mut count = HOST_CPU_LOAD_INFO_COUNT;
        let kr = unsafe {
            host_statistics(
                cached_host_port(),
                HOST_CPU_LOAD_INFO,
                ticks.as_mut_ptr(),
                &mut count,
            )
        };
        if kr != KERN_SUCCESS || count < HOST_CPU_LOAD_INFO_COUNT {
            return None;
        }
        let user = u64::from(ticks[0]);
        let system = u64::from(ticks[1]);
        let idle = u64::from(ticks[2]);
        let nice = u64::from(ticks[3]);
        let total = user.saturating_add(system).saturating_add(idle).saturating_add(nice);
        if total == 0 {
            return None;
        }
        Some((total, idle))
    }
}

#[cfg(not(target_os = "macos"))]
mod imp {
    pub fn sample_cpu_ticks() -> Option<(u64, u64)> {
        None
    }
}

pub fn sample_cpu_ticks() -> Option<(u64, u64)> {
    imp::sample_cpu_ticks()
}

#[cfg(all(test, target_os = "macos"))]
mod tests {
    use super::sample_cpu_ticks;

    #[test]
    fn sample_host_cpu_ticks_returns_valid_totals() {
        let sample = sample_cpu_ticks().expect("macOS Mach host_statistics 应返回有效 CPU 时钟");
        assert!(sample.0 > 0);
        assert!(sample.1 <= sample.0);
    }
}
