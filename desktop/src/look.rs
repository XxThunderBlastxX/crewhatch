//! Colours and small pieces every screen uses. They match web/src/style.css.
use crate::faces;
pub use crate::faces::Mood;
use gpui_kit::component::{Theme, ThemeMode};
use gpui_kit::prelude::*;
use gpui_kit::*;
use std::borrow::Cow;

pub const VOID: u32 = 0x000000;
pub const PAPER: u32 = 0x0c0c0d;
pub const RAISED: u32 = 0x161618;
pub const NEST: u32 = 0x212124;
pub const INK: u32 = 0xf5f5f6;
pub const SOFT: u32 = 0xa0a0a8;
pub const LINE: u32 = 0x242427;
pub const EDGE: u32 = 0x6f6f78;
pub const YOLK: u32 = 0xffc53d;
pub const LEAF: u32 = 0x5bd68f;
pub const ALARM: u32 = 0xff8577;

pub fn set(cx: &mut App) {
    Theme::change(ThemeMode::Dark, None, cx);
    Theme::update(cx, |t| {
        let c = |hex: u32| Hsla::from(rgb(hex));
        t.font_size = px(15.);
        t.radius = px(10.);
        t.radius_lg = px(14.);
        t.colors.background = c(VOID);
        t.colors.foreground = c(INK);
        t.colors.border = c(LINE);
        t.colors.input = c(LINE);
        t.colors.ring = c(EDGE);
        t.colors.caret = c(INK);
        t.colors.muted = c(NEST);
        t.colors.muted_foreground = c(SOFT);
        t.colors.table_head_foreground = c(SOFT);
        t.colors.accent = c(NEST);
        t.colors.accent_foreground = c(INK);
        t.colors.popover = c(RAISED);
        t.colors.popover_foreground = c(INK);
        t.colors.link = c(INK);
        t.colors.link_hover = c(SOFT);
        t.colors.link_active = c(SOFT);
        t.colors.button_primary = c(INK);
        t.colors.button_primary_hover = c(0xdcdce0);
        t.colors.button_primary_active = c(0xc8c8cd);
        t.colors.button_primary_foreground = c(VOID);
        t.colors.button_secondary = c(RAISED);
        t.colors.button_secondary_hover = c(NEST);
        t.colors.button_secondary_active = c(NEST);
        t.colors.button_secondary_foreground = c(INK);
        t.colors.danger = c(ALARM);
        t.colors.scrollbar_thumb = c(0x3a3a40);
        t.colors.scrollbar_thumb_hover = c(EDGE);
    });
}

gpui_kit::assets::icon_assets!(
    Extra,
    [
        ArrowUp,
        AtSign,
        Bell,
        Download,
        File,
        FolderOpen,
        Hash,
        Lock,
        Code,
        LogOut,
        GitBranch,
        Search,
        Square,
        ChevronRight,
        ChevronDown,
        MessageSquareReply,
        Paperclip,
        X,
    ]
);

/// The kit's own icons, a few more, and the pictures of the
/// egg and the animals.
pub struct Assets;

impl AssetSource for Assets {
    fn load(&self, path: &str) -> Result<Option<Cow<'static, [u8]>>> {
        if path == "mark.svg" {
            return Ok(Some(Cow::Borrowed(include_bytes!("../assets/mark.svg"))));
        }
        if let Some(face) = faces::picture(path) {
            return Ok(Some(Cow::Owned(face)));
        }
        match Extra.load(path)? {
            Some(found) => Ok(Some(found)),
            None => gpui_kit::assets::Assets.load(path),
        }
    }
    fn list(&self, path: &str) -> Result<Vec<SharedString>> {
        gpui_kit::assets::Assets.list(path)
    }
}

pub fn mark(size: f32) -> Img {
    img("mark.svg").size(px(size)).flex_shrink_0()
}

fn initials(name: &str) -> String {
    name.split_whitespace()
        .filter_map(|w| w.chars().next())
        .take(2)
        .flat_map(char::to_uppercase)
        .collect()
}

fn face(size: f32, name: &str) -> Div {
    div()
        .size(px(size))
        .flex_shrink_0()
        .flex()
        .items_center()
        .justify_center()
        .text_size(px(size * 0.38))
        .font_weight(FontWeight::SEMIBOLD)
        .child(initials(name))
}

/// Everyone keeps the same colour everywhere, so it comes from the name.
pub fn person(name: &str, size: f32) -> Div {
    let hue = name
        .chars()
        .fold(0u32, |n, c| n.wrapping_mul(31).wrapping_add(c as u32))
        % 360;
    face(size, name)
        .rounded_full()
        .bg(hsla(hue as f32 / 360., 0.32, 0.38, 1.))
        .text_color(rgb(INK))
}

/// An AI teammate is an animal. Its role decides which, and the colour.
pub fn bot(role: Option<&crate::types::Role>, mood: Mood, size: f32) -> Img {
    let (animal, color) = role.map_or(("", ""), |r| (&r.look, &r.color));
    img(faces::path(animal, color, mood))
        .size(px(size))
        .flex_shrink_0()
}

/// Something went wrong, in the colour for that, read out by screen readers.
pub fn problem(text: impl Into<SharedString>) -> Stateful<Div> {
    let text = text.into();
    div()
        .id("problem")
        .role(Role::Alert)
        .aria_label(text.clone())
        .text_color(rgb(ALARM))
        .child(text)
}

#[cfg(test)]
mod tests {
    #[test]
    fn initials() {
        assert_eq!(super::initials("asha rao k"), "AR");
        assert_eq!(super::initials("  Engineer "), "E");
        assert_eq!(super::initials("ßeta"), "SS");
        assert_eq!(super::initials(""), "");
    }
}
