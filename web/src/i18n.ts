export type Language = 'en' | 'zh-CN' | 'zh-HK';

const en = {
  selectAll: 'Select all loaded items',
  event_cursor_expired: 'Some upload events were cleared. Reload retained records and reconcile the upload tasks.',
  operation_result_uncertain: 'The result needs verification. Keep the task record and check the actual files.',
  files: 'Files', tasks: 'Tasks', locations: 'Locations', signIn: 'Sign in', signOut: 'Sign out',
  username: 'NAS account', password: 'Password', language: 'Language', loginHint: 'Sign in with your NAS account to access the folders configured by your administrator.',
  loginBusy: 'Signing in…', search: 'Filter this list', refresh: 'Refresh', upload: 'Upload', newFolder: 'New folder',
  copy: 'Copy', delete: 'Delete', download: 'Download', name: 'Name', date: 'Date modified', size: 'Size',
  allFiles: 'All files', back: 'Back', root: 'Root folder', empty: 'This folder is empty', noMatch: 'No matching items',
  loadMore: 'Load more', loading: 'Loading…', retry: 'Retry', cancel: 'Cancel', confirm: 'Confirm',
  selected: '{count} selected', listed: '{count} items loaded', clearSelection: 'Clear selection', select: 'Select {name}',
  noRoots: 'No folders have been assigned to this account.', folderName: 'Folder name', create: 'Create',
  targetFolder: 'Destination folder', chooseFolder: 'Choose this folder', copyHere: 'Copy here',
  deleteTitle: 'Permanently delete these items?', deleteHint: 'Deleted files cannot be restored by NFM. Check the names before continuing.',
  busy: 'Working…', copied: 'Copy task submitted', deleted: 'Deletion task submitted', created: 'Folder created',
  uploadHint: 'Uploads use a temporary file. Completing or cancelling an upload requires rename and deletion permissions.',
  uploadActive: 'Uploading {name}', uploadComplete: 'Upload completed', uploadInterrupted: 'Upload paused. Keep this page open to retry using the same selected file.',
  uploadRetry: 'Retry upload', uploadStop: 'Stop upload', finish: 'Finish upload',
  noTasks: 'No tasks yet', typeCopy: 'Copy', typeDelete: 'Delete', typeUpload: 'Upload',
  queued: 'Queued', running: 'Running', stopping: 'Stopping', stopped: 'Stopped', succeeded: 'Completed',
  partial: 'Partially completed', failed: 'Failed', needs_verification: 'Verification required', preparing: 'Preparing',
  registered: 'Waiting for data', receiving: 'Receiving', ready: 'Ready to finish', committing: 'Finishing', cancelling: 'Cancelling',
  completed: 'Completed', cancelled: 'Cancelled', progress: '{count} items · {bytes}', taskID: 'Task ID',
  details: 'Details', close: 'Close', localFolder: 'Current folder', cancelTask: 'Cancel task',
  unauthorized: 'Sign-in failed or your session has expired. Check your NAS account and password, then sign in again.',
  permission_denied: 'Your NAS account does not have permission for this operation.', not_found: 'The item is no longer available. Refresh the folder.',
  invalid_request: 'Check the input and try again.', invalid_path: 'The name or path is invalid.',
  timeout: 'The NAS response timed out. Check the connection and retry.', nas_unavailable: 'Cannot connect to the NAS. Please try again later.',
  source_changed: 'The source changed. Refresh before submitting another task.', conflict: 'An item with this name already exists.',
  queue_full: 'The service is busy. Please try again later.', active_transfer: 'An upload is using this item. Finish or cancel it first.',
  upload_result_uncertain: 'The upload result needs verification. Keep the task record and check the target folder.',
  insufficient_space: 'There is not enough available space.', unsupported_file_type: 'The NAS cannot safely perform this operation on this item.',
  private_directory_permissions: 'The NAS could not establish a private task directory. Ask your administrator to check folder permissions.',
  process_interrupted: 'The service restarted during this task. Check the actual files before continuing.',
  upload_incomplete: 'The file has not finished uploading.', offset_mismatch: 'The upload position changed. Retry to check the confirmed position.',
  precondition_failed: 'The file changed. Refresh the folder before downloading.', root_mapping_changed: 'The configured folder changed. Ask the administrator to verify this task.',
  request_interrupted: 'The upload connection was interrupted.', cleanup_result_unknown: 'Cleanup could not be confirmed. Check the temporary file.',
  storage_failure: 'The operation failed. Check the NAS connection and the task details.', network_error: 'The connection was interrupted. Please try again.',
  capability_unavailable: 'This feature is not enabled on this server.', internal_error: 'The service could not complete this request.',
} as const;

type Key = keyof typeof en;
const cn: Record<Key, string> = {
  selectAll:'选择已加载的全部项目',
  event_cursor_expired:'部分上传事件记录已清理，请重新获取保留记录并核对上传任务。',
  operation_result_uncertain:'操作结果待核验，请保留任务记录并检查实际文件。',
  files:'文件', tasks:'任务', locations:'位置', signIn:'登录', signOut:'退出登录', username:'NAS 账号', password:'密码', language:'语言',
  loginHint:'使用 NAS 账号登录，访问管理员配置的目录。', loginBusy:'正在登录…', search:'筛选当前列表', refresh:'刷新', upload:'上传', newFolder:'新建文件夹',
  copy:'复制', delete:'删除', download:'下载', name:'名称', date:'修改日期', size:'大小', allFiles:'全部文件', back:'返回', root:'根目录', empty:'此文件夹为空', noMatch:'没有匹配项',
  loadMore:'加载更多', loading:'正在加载…', retry:'重试', cancel:'取消', confirm:'确认', selected:'已选 {count} 项', listed:'已加载 {count} 项', clearSelection:'清除选择', select:'选择 {name}',
  noRoots:'此账号尚未分配可访问的目录。', folderName:'文件夹名称', create:'创建', targetFolder:'目标文件夹', chooseFolder:'选择此文件夹', copyHere:'复制到此处',
  deleteTitle:'永久删除这些项目？', deleteHint:'NFM 无法恢复已删除的文件，请核对名称后再继续。', busy:'正在处理…', copied:'已提交复制任务', deleted:'已提交删除任务', created:'文件夹已创建',
  uploadHint:'上传会使用临时文件，完成上传和取消清理需要重命名、删除权限。', uploadActive:'正在上传 {name}', uploadComplete:'上传完成', uploadInterrupted:'上传已暂停，保留此页面后可重试同一个已选文件。',
  uploadRetry:'重试上传', uploadStop:'停止上传', finish:'完成上传', noTasks:'暂无任务', typeCopy:'复制', typeDelete:'删除', typeUpload:'上传', queued:'等待中', running:'正在执行', stopping:'正在停止', stopped:'已停止',
  succeeded:'已完成', partial:'部分完成', failed:'失败', needs_verification:'待核验', preparing:'正在准备', registered:'等待数据', receiving:'正在接收', ready:'待完成提交', committing:'正在完成上传', cancelling:'正在取消',
  completed:'已完成', cancelled:'已取消', progress:'{count} 项 · {bytes}', taskID:'任务 ID', details:'详情', close:'关闭', localFolder:'当前文件夹', cancelTask:'取消任务',
  unauthorized:'登录失败或会话已过期，请核对 NAS 账号和密码后重新登录。', permission_denied:'你的 NAS 账号没有执行此操作的权限。', not_found:'该项目已不存在，请刷新目录。', invalid_request:'请检查输入后重试。', invalid_path:'名称或路径无效。',
  timeout:'NAS 响应超时，请检查连接后重试。', nas_unavailable:'暂时无法连接 NAS，请稍后重试。', source_changed:'源项目已变化，请刷新后重新提交任务。', conflict:'已存在同名项目。', queue_full:'服务正忙，请稍后重试。', active_transfer:'有上传任务正在使用此项目，请先完成或取消上传。',
  upload_result_uncertain:'上传结果待核验，请保留任务记录并检查目标目录。', insufficient_space:'可用空间不足。', unsupported_file_type:'NAS 无法对此项目安全执行该操作。', private_directory_permissions:'NAS 无法建立私有任务目录，请管理员核对文件夹权限。',
  process_interrupted:'服务在任务执行期间重启，请核对实际文件后再继续。', upload_incomplete:'文件尚未上传完成。', offset_mismatch:'上传偏移已变化，请重试以核对已确认的位置。', precondition_failed:'文件已变化，请刷新后再下载。', root_mapping_changed:'配置的目录已变化，请管理员核验此任务。',
  request_interrupted:'上传连接已中断。', cleanup_result_unknown:'未能确认清理结果，请核对临时文件。', storage_failure:'操作失败，请检查 NAS 连接及任务详情。', network_error:'连接已中断，请重试。', capability_unavailable:'此服务尚未启用该功能。', internal_error:'服务暂时无法完成此请求。',
};

const hk: Record<Key, string> = {
  selectAll:'選取已載入的所有項目',
  event_cursor_expired:'部分上載事件記錄已清理，請重新取得保留記錄並核對上載工作。',
  operation_result_uncertain:'操作結果待核實，請保留工作記錄並檢查實際檔案。',
  files:'檔案', tasks:'工作', locations:'位置', signIn:'登入', signOut:'登出', username:'NAS 帳戶', password:'密碼', language:'語言',
  loginHint:'使用 NAS 帳戶登入，存取管理員設定的資料夾。', loginBusy:'正在登入…', search:'篩選目前清單', refresh:'重新整理', upload:'上載', newFolder:'新增資料夾',
  copy:'複製', delete:'刪除', download:'下載', name:'名稱', date:'修改日期', size:'大小', allFiles:'所有檔案', back:'返回', root:'根目錄', empty:'此資料夾是空的', noMatch:'沒有符合項目',
  loadMore:'載入更多', loading:'正在載入…', retry:'重試', cancel:'取消', confirm:'確認', selected:'已選 {count} 項', listed:'已載入 {count} 項', clearSelection:'清除選取', select:'選取 {name}',
  noRoots:'此帳戶尚未獲分配可存取的資料夾。', folderName:'資料夾名稱', create:'建立', targetFolder:'目的地資料夾', chooseFolder:'選取此資料夾', copyHere:'複製至此處',
  deleteTitle:'永久刪除這些項目？', deleteHint:'NFM 無法復原已刪除的檔案，請核對名稱後再繼續。', busy:'正在處理…', copied:'已提交複製工作', deleted:'已提交刪除工作', created:'已建立資料夾',
  uploadHint:'上載會使用暫存檔案，完成上載及取消清理需要重新命名、刪除權限。', uploadActive:'正在上載 {name}', uploadComplete:'上載完成', uploadInterrupted:'上載已暫停，保留此頁面後可重試同一個已選檔案。',
  uploadRetry:'重試上載', uploadStop:'停止上載', finish:'完成上載', noTasks:'暫無工作', typeCopy:'複製', typeDelete:'刪除', typeUpload:'上載', queued:'等候中', running:'正在執行', stopping:'正在停止', stopped:'已停止',
  succeeded:'已完成', partial:'部分完成', failed:'失敗', needs_verification:'待核實', preparing:'正在準備', registered:'等候資料', receiving:'正在接收', ready:'待完成提交', committing:'正在完成上載', cancelling:'正在取消',
  completed:'已完成', cancelled:'已取消', progress:'{count} 項 · {bytes}', taskID:'工作 ID', details:'詳情', close:'關閉', localFolder:'目前資料夾', cancelTask:'取消工作',
  unauthorized:'登入失敗或工作階段已過期，請核對 NAS 帳戶及密碼後重新登入。', permission_denied:'你的 NAS 帳戶沒有執行此操作的權限。', not_found:'該項目已不存在，請重新整理資料夾。', invalid_request:'請檢查輸入後重試。', invalid_path:'名稱或路徑無效。',
  timeout:'NAS 回應逾時，請檢查連線後重試。', nas_unavailable:'暫時無法連線至 NAS，請稍後重試。', source_changed:'來源項目已變更，請重新整理後再提交工作。', conflict:'已存在同名項目。', queue_full:'服務忙碌中，請稍後重試。', active_transfer:'有上載工作正在使用此項目，請先完成或取消上載。',
  upload_result_uncertain:'上載結果待核實，請保留工作記錄並檢查目的地資料夾。', insufficient_space:'可用空間不足。', unsupported_file_type:'NAS 無法對此項目安全執行該操作。', private_directory_permissions:'NAS 無法建立私人工作資料夾，請管理員核對資料夾權限。',
  process_interrupted:'服務在工作執行期間重新啟動，請核對實際檔案後再繼續。', upload_incomplete:'檔案尚未完成上載。', offset_mismatch:'上載位置已變更，請重試以核對已確認的位置。', precondition_failed:'檔案已變更，請重新整理後再下載。', root_mapping_changed:'設定的資料夾已變更，請管理員核實此工作。',
  request_interrupted:'上載連線已中斷。', cleanup_result_unknown:'未能確認清理結果，請核對暫存檔案。', storage_failure:'操作失敗，請檢查 NAS 連線及工作詳情。', network_error:'連線已中斷，請重試。', capability_unavailable:'此服務尚未啟用該功能。', internal_error:'服務暫時無法完成此要求。',
};

export function initialLanguage(): Language {
  try { const saved = localStorage.getItem('nfm-server-language'); if (saved === 'en' || saved === 'zh-CN' || saved === 'zh-HK') return saved; } catch { /* Private browsing can disable storage. */ }
  const value = navigator.language.toLowerCase();
  return value.startsWith('zh') ? /hk|tw|mo|hant/.test(value) ? 'zh-HK' : 'zh-CN' : 'en';
}

export function translator(language: Language) {
  const messages = language === 'en' ? en : language === 'zh-HK' ? hk : cn;
  return (key: string, params: Record<string, string | number> = {}) => {
    let value: string = messages[key as Key] ?? messages.storage_failure;
    for (const [name, replacement] of Object.entries(params)) value = value.replaceAll(`{${name}}`, String(replacement));
    return value;
  };
}
export type Translate = ReturnType<typeof translator>;
