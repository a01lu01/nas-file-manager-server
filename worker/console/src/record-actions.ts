type Entry = { key: string; state?: string; ended?: number; reviewed?: number; protected?: boolean }
export function editable(rows: Entry[]) {
  return rows.filter(row => row.ended && !row.protected && row.state !== 'running')
    .map(({key, ended, reviewed}) => ({key, ended, reviewed}))
}
export type Edit = { action: 'review' | 'undo' | 'delete'; rows: ReturnType<typeof editable> }


export const recordWords: Record<string, [string,string,string]> = {
  yielded: ['已让出','已交還','Returned to queue'],
  remainingTime: ['预计剩余','預計剩餘','Remaining'],
  estimateUnknown: ['待估算','待估算','Estimating'],
  dualPrimary: ['第二路等待首个 NVENC 编码任务','第二路等待首個 NVENC 編碼工作','Second slot waiting for an NVENC encode'],
  dualPolicy: ['第二路等待本机资源或设置允许','第二路等待本機資源或設定允許','Second slot waiting for local policy or resources'],
  dualPermission: ['第二路等待编码授权或 Server 支持','第二路等待編碼授權或 Server 支援','Second slot waiting for authorization or Server support'],
  dualMemory: ['第二路可用内存不足','第二路可用記憶體不足','Not enough RAM for a second job'],
  dualVRAM: ['第二路可用显存不足或无法读取','第二路可用顯示記憶體不足或無法讀取','Insufficient or unknown GPU memory for a second job'],
  dualHours: ['第二路等待 GPU 使用时段','第二路等待 GPU 使用時段','Second slot waiting for GPU hours'],
  dualQueue: ['第二路等待匹配任务或可用租约','第二路等待相符工作或可用租約','Second slot waiting for a matching job or lease'],
  dualServer: ['第二路领取请求失败','第二路領取請求失敗','Second claim failed'],
  dualDisk: ['第二路等待工作盘空间','第二路等待工作磁碟空間','Second slot waiting for workspace capacity'],
  removeRecord: ['删除记录','刪除記錄','Delete record'],
  removeAllRecords: ['清空记录','清空記錄','Clear history'],
  removeScope: ['将删除本机全部分页和筛选范围内外的 {count} 条历史记录。保留正在处理、等待恢复和新产生的记录。','將刪除此機所有分頁及篩選範圍內外的 {count} 條歷史記錄。保留處理中、待復原及新增的記錄。','Delete {count} local records across all pages, including hidden results. Active, recoverable and new entries are kept.'],
  removeOne: ['将删除这 1 条本机记录。','將刪除此 1 條本機記錄。','Delete this one local record.'],
  localChange: ['仅修改本机记录，文件和 Server 任务不受影响。','僅修改此機記錄，檔案及 Server 工作不受影響。','Only local history changes. Files and Server jobs are unaffected.'],
  reviewDone: ['标为已完成','標示為已完成','Mark complete'],
  reviewUndo: ['撤销核查','撤銷核查','Undo review'],
  reviewedLocal: ['已完成（手动核查）','已完成（手動核對）','Completed (reviewed)'],
  initialResult: ['原始结果','原始結果','Original result'],
  reviewedAt: ['核查时间','核對時間','Review time'],
  moreRecord: ['技术详情','技術詳情','Technical details'],
  recordRefresh: ['记录已变更，请刷新后重试。','記錄已變更，請重新整理後再試。','History changed. Refresh before trying again.'],
  recordError: ['无法保存修改，请检查工作盘并刷新记录。','無法儲存修改，請檢查工作磁碟並重新整理記錄。','Could not save. Check the workspace and refresh history.'],
  waitingRecovery: ['等待恢复','等待復原','Pending recovery'],
}
