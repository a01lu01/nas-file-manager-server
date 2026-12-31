fn main() {
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("macos") {
        println!("cargo:rerun-if-changed=src/mac_intake.m");
        cc::Build::new()
            .file("src/mac_intake.m")
            .flag("-fobjc-arc")
            .flag("-fblocks")
            .compile("mac_intake");
        for framework in ["Foundation", "IOKit", "UserNotifications"] {
            println!("cargo:rustc-link-lib=framework={framework}");
        }
    }

    tauri_build::build()
}
