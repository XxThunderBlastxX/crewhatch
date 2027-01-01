//! Gives the Windows program its icon, name and version.
fn main() {
    println!("cargo:rerun-if-changed=build.rs");
    println!("cargo:rerun-if-changed=assets/icon/icon.ico");
    #[cfg(windows)]
    winresource::WindowsResource::new()
        .set_icon("assets/icon/icon.ico")
        .set("ProductName", "Crewhatch")
        .set("FileDescription", "Crewhatch")
        .compile()
        .expect("the icon goes into the program");
}
