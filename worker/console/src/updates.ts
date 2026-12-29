export type Update = {
  status: 'available' | 'latest' | 'incompatible' | 'downloaded'
  channel: 'internal' | 'release'
  current: string
  currentBuild: string
  version: string
  build: number
  minimumVersion: string
  file: string
  sha256: string
  sizeBytes: number
  notes: Record<string, string>
  ticket?: string
  auto?: boolean
}

export type Installation = {
  phase:
    | 'idle'
    | 'download'
    | 'verify'
    | 'waiting'
    | 'ready'
    | 'switching'
    | 'installed'
    | 'cancelling'
    | 'rollback'
    | 'failed'
  percent: number
  busy?: boolean
  reason?: string
}
export function installing(i?: Installation) {
  return !!i && ['download', 'verify', 'waiting', 'ready', 'switching', 'cancelling'].includes(i.phase)
}
export function installText(i: Installation) {
  if (i.reason && Object.hasOwn(updateWords, i.reason)) return i.reason
  return 'install_' + i.phase
}

export function updateNotes(item: Update, locale: string) {
  return item.notes[locale === 'zh-TW' ? 'zh-HK' : locale] || item.notes.en
}

export const updateWords: Record<string, [string, string, string]> = {
  installNow: ['更新并重启', '更新並重新啟動', 'Update and restart'],
  installLater: ['任务完成后自动更新', '工作完成後自動更新', 'Update when jobs finish'],
  installCancel: ['取消更新', '取消更新', 'Cancel update'],
  installDismiss: ['稍后', '稍後', 'Later'],
  installDirty: [
    '请先保存或撤销未保存的更改。',
    '請先儲存或撤銷未儲存的更改。',
    'Save or discard pending changes first.',
  ],
  install_download: ['正在下载更新 {n}%', '正在下載更新 {n}%', 'Downloading update {n}%'],
  install_verify: [
    '正在校验更新包及安装环境',
    '正在驗證更新套件及安裝環境',
    'Checking package and installation',
  ],
  install_waiting: [
    '已暂停接新单，正在等待任务与回执完成。',
    '已暫停接新工作，正在等待工作及回執完成。',
    'New jobs paused. Waiting for tasks and receipts.',
  ],
  install_ready: ['任务已完成，准备重启', '工作已完成，準備重新啟動', 'Ready to restart'],
  install_switching: [
    '正在切换版本并重新启动…',
    '正在切換版本並重新啟動…',
    'Switching versions and restarting…',
  ],
  install_installed: [
    '上次更新已安装，启动检查通过。',
    '上次更新已安裝，啟動檢查通過。',
    'The previous update passed startup checks.',
  ],
  install_cancelling: ['正在取消更新…', '正在取消更新…', 'Cancelling update…'],
  update_rolled_back: [
    '上次更新未完成，仍使用原版本。',
    '上次更新未完成，仍使用原版本。',
    'The previous update failed. The original version is in use.',
  ],
  update_space: [
    '安装盘空间不足，请清理空间后重试。',
    '安裝磁碟空間不足，請清理空間後重試。',
    'Free space on the installation drive and retry.',
  ],
  update_signature: [
    '未能确认更新签名，已停用自动安装。',
    '未能確認更新簽署，已停用自動安裝。',
    'Update signature could not be verified. Automatic installation is disabled.',
  ],
  update_install_failed: [
    '暂时无法安装，请检查安装目录权限或手动下载。',
    '暫時無法安裝，請檢查安裝目錄權限或手動下載。',
    'Check installation permissions or download manually.',
  ],
  update_stopped: [
    '请先启动节点，或手动下载更新。',
    '請先啟動節點，或手動下載更新。',
    'Start the worker or download the update manually.',
  ],
  updateCheck: ['检查更新', '檢查更新', 'Check for updates'],
  updateCurrent: [
    '当前版本 {version} · 构建 {build}',
    '目前版本 {version} · 建置 {build}',
    'Current version {version} · Build {build}',
  ],
  updateLatest: ['当前已是最新版本', '目前已是最新版本', 'You are up to date'],
  updateAvailable: [
    '新版本 {version} · 构建 {build}',
    '新版本 {version} · 建置 {build}',
    'Version {version} · Build {build} available',
  ],
  updateMin: [
    '请先手动升级至 {version} 或更高版本',
    '請先手動升級至 {version} 或更新版本',
    'First install version {version} or later manually',
  ],
  updateLinux: [
    '请由管理员核对安装包，待任务结束后部署。',
    '請管理員核對安裝套件，待工作結束後部署。',
    'Ask an administrator to verify the package and deploy after jobs finish.',
  ],
  updateInternal: ['内测 · 局域网', '內測 · 區域網絡', 'Internal · LAN'],
  updateOfficial: ['正式版 · 官网', '正式版 · 官網', 'Release · Official website'],
  updateDownload: ['下载并校验', '下載並驗證', 'Download and verify'],
  updateDownloading: ['正在下载并校验安装包…', '正在下載並驗證安裝套件…', 'Downloading and verifying…'],
  updateSaved: [
    '校验通过。请等任务结束，从托盘或菜单栏退出媒体机，再打开「下载」中的安装包。',
    '驗證通過。請待工作結束，從系統匣或選單列退出媒體機，再開啟「下載」中的安裝套件。',
    'Verified. Wait for jobs to finish, quit the worker from the tray or menu bar, then open the installer in Downloads.',
  ],
  update_missing: [
    '更新源暂未提供此平台的版本清单或安装包。',
    '更新來源暫未提供此平台的版本清單或安裝套件。',
    'The update feed has no manifest or package for this platform yet.',
  ],
  update_lan_offline: [
    '无法访问内测更新源，请连接公司网络后重试。',
    '無法連線至內測更新來源，請連接公司網絡後重試。',
    'Connect to the company network and try again.',
  ],
  update_unconfigured: ['尚未配置更新源。', '尚未設定更新來源。', 'Update feed is not configured.'],
  update_offline: [
    '暂时无法访问更新源，请稍后再试。',
    '暫時無法存取更新來源，請稍後再試。',
    'Update service unavailable. Please try later.',
  ],
  update_invalid: [
    '更新信息不匹配，已停止更新。',
    '更新資料不符，已停止更新。',
    'Invalid or unexpected update information.',
  ],
  update_integrity: [
    '安装包校验失败，已丢弃下载内容。',
    '安裝套件驗證失敗，已捨棄下載內容。',
    'Verification failed. The download was discarded.',
  ],
  update_download_failed: [
    '下载中断，请检查网络和磁盘空间。',
    '下載中斷，請檢查網絡及磁碟空間。',
    'Download interrupted. Check the network and available disk space.',
  ],
  update_changed: [
    '可用版本已变化，请重新检查。',
    '可用版本已變更，請重新檢查。',
    'The available release changed. Check again.',
  ],
  update_exists: [
    '下载目录中已有同名文件，请先将其移走。',
    '下載資料夾已有同名檔案，請先將其移走。',
    'Move the existing file out of Downloads first.',
  ],
  update_storage: [
    '无法保存到下载目录，请检查空间及权限。',
    '無法儲存至下載資料夾，請檢查空間及權限。',
    'Check disk space and permission to write to Downloads.',
  ],
  update_platform: [
    '暂不支持此平台更新。',
    '暫不支援此平台更新。',
    'Updates are unavailable on this platform.',
  ],
  update_busy: ['已有更新请求正在处理。', '正在處理另一個更新要求。', 'An update request is in progress.'],
  update_helper: [
    '无法验证或启动内置更新组件。',
    '無法驗證或啟動內置更新元件。',
    'Could not verify or start the bundled updater.',
  ],
}
