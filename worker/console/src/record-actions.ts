type Entry = { key: string; state?: string; ended?: number; reviewed?: number; protected?: boolean }
export function editable(rows: Entry[]) {
  return rows.filter(row => row.ended && !row.protected && row.state !== 'running')
    .map(({key, ended, reviewed}) => ({key, ended, reviewed}))
}
export type Edit = { action: 'review' | 'undo' | 'delete'; rows: ReturnType<typeof editable> }


export const recordWords: Record<string, [string,string,string]> = {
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
