//! Keeps the sign-in between runs, in the place the system has for passwords:
//! Keychain on a Mac, Credential Manager on Windows, Secret Service on Linux.
//! Without such a place nothing is written down, and the app asks again.
use serde::{Deserialize, Serialize};

#[derive(Clone, Default, Serialize, Deserialize, PartialEq, Debug)]
#[serde(default)]
pub struct Kept {
    pub address: String,
    /// Empty after signing out. The address stays, so it needn't be typed again.
    pub cookie: String,
    pub team: String,
}

fn entry() -> keyring::v1::Result<keyring::v1::Entry> {
    // A separate name for trying things out next to a real sign-in.
    let name = std::env::var("CREWHATCH_DESKTOP_PROFILE").unwrap_or_else(|_| "default".into());
    keyring::v1::Entry::new("crewhatch-desktop", &name)
}

/// Can wait for the person, because the system may ask before it gives this out.
pub fn load() -> Kept {
    entry()
        .and_then(|e| e.get_password())
        .ok()
        .and_then(|text| serde_json::from_str(&text).ok())
        .unwrap_or_default()
}

/// Returns false when the system has no such place or refused.
pub fn save(kept: &Kept) -> bool {
    let text = serde_json::to_string(kept).expect("plain text fields");
    entry().and_then(|e| e.set_password(&text)).is_ok()
}
