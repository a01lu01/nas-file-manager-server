export type Verification = { decoder: string; gpu_ms?: number; cpu_ms?: number; reason?: string }
export const verificationWords: Record<string, [string, string, string]> = {
  verifyOriginal: ["原片解码核验", "原片解碼核驗", "Source decode check"],
  verifyOutput: ["成品解码核验", "成品解碼核驗", "Output decode check"],
  verify_decode_failed: ["硬件解码失败", "硬件解碼失敗", "Hardware decode failed"],
  verify_frame_count: ["帧数不符", "影格數目不符", "Frame count mismatch"],
  verify_duration: ["时长不符", "時長不符", "Duration mismatch"],
  verify_cpu: ["CPU 复核", "CPU 複核", "CPU recheck"],
}

export function verificationText(record: Verification, t: (key: string) => string) {
  const seconds = (ms = 0) => (ms / 1000).toFixed(2) + ' s'
  if (record.reason) return `NVDEC ${seconds(record.gpu_ms)} · ${t(record.reason)} → ${t('verify_cpu')} ${seconds(record.cpu_ms)}`
  return record.decoder + ' · ' + seconds(record.decoder === 'CPU' ? record.cpu_ms : record.gpu_ms)
}
