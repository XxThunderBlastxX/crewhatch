//! The first screen: which server, and who you are.
use crate::look::{self, *};
use crate::server::{Refused, Server, clean_address};
use gpui_kit::component::button::{Button, ButtonVariants};
use gpui_kit::component::input::{Input, InputContentType, InputEvent, InputState};
use gpui_kit::component::{Disableable, Sizable, Size};
use gpui_kit::prelude::*;
use gpui_kit::*;

pub struct SignedIn(pub Server);

pub struct SignIn {
    address: Entity<InputState>,
    email: Entity<InputState>,
    password: Entity<InputState>,
    busy: bool,
    problem: Option<SharedString>,
    /// The server offers Google, which this app can't do yet.
    google: bool,
    _keep: Vec<Subscription>,
}

impl EventEmitter<SignedIn> for SignIn {}

impl SignIn {
    pub fn new(
        address: &str,
        problem: Option<SharedString>,
        window: &mut Window,
        cx: &mut Context<Self>,
    ) -> Self {
        let known = address.to_string();
        let first = known.is_empty();
        let address = cx.new(|cx| {
            InputState::new(window, cx)
                .placeholder("crew.example.com")
                .default_value(known)
        });
        let email = cx.new(|cx| InputState::new(window, cx).placeholder("you@example.com"));
        let password = cx.new(|cx| InputState::new(window, cx).masked(true));
        let keep = [&address, &email, &password]
            .map(|input| {
                cx.subscribe_in(input, window, |this, _, event: &InputEvent, window, cx| {
                    if let InputEvent::PressEnter { .. } = event {
                        this.go(window, cx);
                    }
                })
            })
            .into();
        let start = if first { &address } else { &email };
        start.update(cx, |i, cx| i.focus(window, cx));
        Self {
            address,
            email,
            password,
            busy: false,
            problem,
            google: false,
            _keep: keep,
        }
    }

    fn go(&mut self, window: &mut Window, cx: &mut Context<Self>) {
        if self.busy {
            return;
        }
        self.problem = None;
        cx.notify();
        let address = match clean_address(&self.address.read(cx).value()) {
            Ok(address) => address,
            Err(why) => {
                self.problem = Some(why.into());
                return self.address.update(cx, |i, cx| i.focus(window, cx));
            }
        };
        // Enter on an earlier line goes to the first one that is still empty.
        for input in [&self.email, &self.password] {
            if input.read(cx).value().trim().is_empty() {
                return input.update(cx, |i, cx| i.focus(window, cx));
            }
        }
        let email = self.email.read(cx).value().trim().to_string();
        let password = self.password.read(cx).value().to_string();
        self.busy = true;
        cx.spawn_in(window, async move |this, cx| {
            let server = Server::new(&address, "");
            let mut google = false;
            let result: Result<Server, Refused> = async {
                google = server.ways().await?.google;
                server.sign_in(&email, &password).await
            }
            .await;
            let _ = this.update_in(cx, |this, window, cx| {
                this.busy = false;
                this.google = google;
                match result {
                    Ok(server) => cx.emit(SignedIn(server)),
                    Err(e) => {
                        this.problem = Some(e.message.into());
                        if e.status == 401 {
                            this.password.update(cx, |i, cx| {
                                i.set_value("", window, cx);
                                i.focus(window, cx);
                            });
                        }
                    }
                }
                cx.notify();
            });
        })
        .detach();
    }

    fn field(
        &self,
        name: &'static str,
        input: &Entity<InputState>,
        kind: InputContentType,
    ) -> impl IntoElement {
        let field = Input::new(input)
            .aria_label(name)
            .content_type(kind)
            .disabled(self.busy)
            .with_size(Size::Large);
        div()
            .flex()
            .flex_col()
            .gap_1p5()
            .child(div().text_sm().text_color(rgb(SOFT)).child(name))
            .child(field)
    }
}

impl Render for SignIn {
    fn render(&mut self, _: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        div()
            .size_full()
            .flex()
            .items_center()
            .justify_center()
            .child(
                div()
                    .w(px(380.))
                    .flex()
                    .flex_col()
                    .gap_4()
                    .child(look::mark(52.))
                    .child(
                        div()
                            .text_2xl()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child("Sign in to Crewhatch"),
                    )
                    .child(self.field("Server address", &self.address, InputContentType::Url))
                    .child(self.field("Email", &self.email, InputContentType::EmailAddress))
                    .child(self.field("Password", &self.password, InputContentType::Password))
                    .children(self.problem.clone().map(look::problem))
                    .when(self.google, |d| {
                        d.child(div().text_sm().text_color(rgb(SOFT)).child(
                            "Signing in with Google doesn't work in this app yet. To get a \
                             password, open the sign-in page in your browser and choose \"Forgot your password?\".",
                        ))
                    })
                    .child(
                        Button::new("sign-in")
                            .primary()
                            .with_size(Size::Large)
                            .label(if self.busy { "Signing in" } else { "Sign in" })
                            .loading(self.busy)
                            .disabled(self.busy)
                            .on_click(cx.listener(|this, _, window, cx| this.go(window, cx))),
                    ),
            )
    }
}
