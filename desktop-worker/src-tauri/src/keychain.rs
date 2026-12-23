use keyring::Entry;

const SERVICE_NAME: &str = "com.nfm.media.worker";
const ACCOUNT_NAME: &str = "node_api_key";

fn entry() -> Result<Entry, String> {
    Entry::new(SERVICE_NAME, ACCOUNT_NAME)
        .map_err(|e| format!("初始化系统安全凭据存储失败: {e}"))
}

/// 将节点 API Key 写入 macOS Keychain 或 Windows Credential Manager。
pub fn store_api_key(key: &str) -> Result<(), String> {
    let trimmed = key.trim();
    if trimmed.len() < 16 {
        return Err("节点 API Key 长度不足".to_string());
    }
    entry()?
        .set_password(trimmed)
        .map_err(|e| format!("写入系统安全凭据失败: {e}"))
}

/// 从系统安全凭据库读取节点 API Key（仅存于内存，绝不回传前端或写入磁盘）。
pub fn load_api_key() -> Result<Option<String>, String> {
    match entry()?.get_password() {
        Ok(val) if !val.trim().is_empty() => Ok(Some(val)),
        Ok(_) => Ok(None),
        Err(keyring::Error::NoEntry) => Ok(None),
        Err(e) => Err(format!("读取系统安全凭据失败: {e}")),
    }
}

pub fn has_api_key() -> bool {
    matches!(load_api_key(), Ok(Some(_)))
}
