//! The Crewhatch desktop app. It talks to the same server as the web app and
//! shows the same chats, without a browser.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod app;
mod compose;
mod faces;
mod files;
mod history;
mod keep;
mod look;
mod server;
mod sign_in;
mod team;
mod text;
mod types;

use gpui_kit::component::input;
use gpui_kit::*;

gpui_kit::actions!(crewhatch, [Quit, Search]);

fn main() {
    gpui_kit::application().with_assets(look::Assets).run(|cx| {
        gpui_kit::init(cx);
        look::set(cx);
        // Windows shows notifications only from programs with a name of their own.
        cx.set_app_identity("Crewhatch.Desktop", "Crewhatch");
        cx.activate(true);
        cx.on_window_closed(|cx, _| cx.quit()).detach();
        cx.on_action(|_: &Quit, cx| cx.quit());
        let quit = if cfg!(target_os = "macos") {
            "cmd-q"
        } else {
            "ctrl-q"
        };
        let search = if cfg!(target_os = "macos") {
            "cmd-k"
        } else {
            "ctrl-k"
        };
        cx.bind_keys([
            KeyBinding::new(quit, Quit, None),
            KeyBinding::new(search, Search, None),
            // In a text box too, where Ctrl+K would delete the rest of the line.
            KeyBinding::new(search, Search, Some("Input")),
        ]);
        // Without an Edit menu a Mac doesn't pass copy and paste on.
        cx.set_menus([
            Menu::new("Crewhatch").items([MenuItem::action("Quit Crewhatch", Quit)]),
            Menu::new("Edit").items([
                MenuItem::os_action("Undo", input::Undo, OsAction::Undo),
                MenuItem::os_action("Redo", input::Redo, OsAction::Redo),
                MenuItem::separator(),
                MenuItem::os_action("Cut", input::Cut, OsAction::Cut),
                MenuItem::os_action("Copy", input::Copy, OsAction::Copy),
                MenuItem::os_action("Paste", input::Paste, OsAction::Paste),
                MenuItem::os_action("Select All", input::SelectAll, OsAction::SelectAll),
                MenuItem::separator(),
                MenuItem::action("Search or Jump to…", Search),
            ]),
        ]);
        let options = WindowOptions {
            // Linux finds the icon by this, through packaging/crewhatch-desktop.desktop.
            app_id: Some("crewhatch-desktop".into()),
            window_bounds: Some(WindowBounds::Windowed(Bounds::centered(
                None,
                window_size(cx.primary_display().map(|d| d.visible_bounds().size)),
                cx,
            ))),
            window_min_size: Some(size(px(720.), px(480.))),
            titlebar: Some(TitlebarOptions {
                title: Some("Crewhatch".into()),
                ..Default::default()
            }),
            ..Default::default()
        };
        gpui_kit::open_window(options, cx, |window, cx| {
            cx.new(|cx| app::App::new(window, cx))
        })
        .detach_and_log_err(cx);
    });
}

/// How large the window opens. Windows adds the title bar and the borders
/// around this, and on a small screen they have to fit too.
fn window_size(screen: Option<Size<Pixels>>) -> Size<Pixels> {
    let usual = size(px(1100.), px(780.));
    match screen {
        Some(s) => usual.min(&size(s.width - px(32.), s.height - px(56.))),
        None => usual,
    }
}

#[cfg(test)]
mod tests {
    use super::{px, size, window_size};

    #[test]
    fn the_window_fits_the_screen() {
        let usual = size(px(1100.), px(780.));
        assert_eq!(window_size(None), usual);
        assert_eq!(window_size(Some(size(px(1920.), px(1040.)))), usual);
        let small = window_size(Some(size(px(1024.), px(720.))));
        assert_eq!(small, size(px(992.), px(664.)));
        let laptop = window_size(Some(size(px(1366.), px(728.))));
        assert_eq!(laptop, size(px(1100.), px(672.)));
    }
}
