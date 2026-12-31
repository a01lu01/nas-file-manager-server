use std::sync::OnceLock;
static HOST: OnceLock<tauri::AppHandle> = OnceLock::new();

pub fn initialize(app: &tauri::AppHandle) {
    let _ = HOST.set(app.clone());
    change([""; 5]);
}
fn reply(token: &str, accept: bool) {
    if token.len() != 32 || !token.bytes().all(|b| b.is_ascii_hexdigit()) {
        return;
    }
    if let Some(app) = HOST.get() {
        crate::tray::dispatch(
            app,
            if accept { "accept" } else { "skip" },
            token.to_owned(),
        );
    }
}

#[cfg(target_os = "macos")]
#[no_mangle]
unsafe extern "C" fn nfm_offer_reply(key: *const std::ffi::c_char, accept: i32) {
    if !key.is_null() {
        if let Ok(token) = std::ffi::CStr::from_ptr(key).to_str() {
            reply(token, accept != 0)
        }
    }
}

#[cfg(target_os = "macos")]
pub fn change(text: [&str; 5]) {
    use std::ffi::{c_char, CString};
    extern "C" {
        fn nfm_offer(
            token: *const c_char,
            title: *const c_char,
            body: *const c_char,
            yes: *const c_char,
            no: *const c_char,
        );
    }
    let s = text.map(|s| CString::new(s).unwrap_or_default());
    unsafe {
        nfm_offer(
            s[0].as_ptr(),
            s[1].as_ptr(),
            s[2].as_ptr(),
            s[3].as_ptr(),
            s[4].as_ptr(),
        )
    }
}
#[cfg(windows)]
pub fn change(text: [&str; 5]) {
    // Notifications can be disabled in Windows. The in-app prompt remains available.
    let _ = toast::replace(text);
}
#[cfg(windows)]
mod toast {
    use std::sync::Mutex;
    use windows::{
        core::{IInspectable, Interface, Result, HSTRING},
        Data::Xml::Dom::XmlDocument,
        Foundation::TypedEventHandler,
        UI::Notifications::{ToastActivatedEventArgs, ToastNotification, ToastNotificationManager},
    };
    static ACTIVE: Mutex<Option<(ToastNotification, i64)>> = Mutex::new(None);
    fn escape(s: &str) -> String {
        s.replace('&', "&amp;")
            .replace('<', "&lt;")
            .replace('>', "&gt;")
            .replace('"', "&quot;")
    }
    pub(super) fn replace([token, title, body, accept, skip]: [&str; 5]) -> Result<()> {
        let id = HSTRING::from("com.nfm.media.worker");
        let sender = ToastNotificationManager::CreateToastNotifierWithId(&id)?;
        let mut active = ACTIVE.lock().unwrap_or_else(|e| e.into_inner());
        if let Some((old, handler)) = active.take() {
            let _ = old.RemoveActivated(handler);
            let _ = sender.Hide(&old);
        }
        let group = HSTRING::from("worker");
        let tag = HSTRING::from("intake");
        if let Ok(h) = ToastNotificationManager::History() {
            let _ = h.RemoveGroupedTagWithId(&tag, &group, &id);
        }
        if token.is_empty() {
            return Ok(());
        }
        let xml = XmlDocument::new()?;
        let markup = format!(
            r#"<toast><visual><binding template="ToastGeneric"><text>{}</text><text>{}</text></binding></visual><actions><action content="{}" arguments="accept"/><action content="{}" arguments="skip"/></actions></toast>"#,
            escape(title),
            escape(body),
            escape(accept),
            escape(skip)
        );
        xml.LoadXml(&HSTRING::from(markup))?;
        let toast = ToastNotification::CreateToastNotification(&xml)?;
        toast.SetTag(&tag)?;
        toast.SetGroup(&group)?;
        let key = token.to_owned();
        let handler = toast.Activated(
            &TypedEventHandler::<ToastNotification, IInspectable>::new(move |_, args| {
                if let Some(args) = args.as_ref() {
                    let action = args
                        .cast::<ToastActivatedEventArgs>()?
                        .Arguments()?
                        .to_string_lossy();
                    if matches!(action.as_str(), "accept" | "skip") {
                        super::reply(&key, action == "accept")
                    }
                }
                Ok(())
            }),
        )?;
        sender.Show(&toast)?;
        *active = Some((toast, handler));
        Ok(())
    }
}
#[cfg(not(any(target_os = "macos", windows)))]
pub fn change(_: [&str; 5]) {}
