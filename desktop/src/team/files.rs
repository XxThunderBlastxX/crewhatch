//! Files in messages. Pictures show by themselves, because they come from our
//! own server, and every file can be saved.
use super::*;
use crate::files;
use crate::types::FileInfo;
use std::path::PathBuf;
use std::sync::Arc;

pub enum Picture {
    Loading,
    Ready(Arc<RenderImage>),
    /// It didn't come, or isn't really a picture. It shows as a file, and is
    /// asked for again after a lost connection.
    Broken,
}

/// A file being saved to this computer.
pub enum Keeping {
    Busy,
    Done(PathBuf),
    Failed(SharedString),
}

fn is_picture(f: &FileInfo) -> bool {
    !f.deleted && f.kind.starts_with("image/")
}

impl Team {
    pub(super) fn missing_pictures(&self, m: &Message) -> Vec<String> {
        let files = m.files.iter();
        files
            .filter(|f| is_picture(f) && !self.pictures.contains_key(&f.id))
            .map(|f| f.id.clone())
            .collect()
    }

    pub(super) fn fetch_pictures(&mut self, ids: Vec<String>, cx: &mut Context<Self>) {
        for id in ids {
            if self.pictures.contains_key(&id) {
                continue;
            }
            self.pictures.insert(id.clone(), Picture::Loading);
            let server = self.server.clone();
            cx.spawn(async move |this, cx| {
                let got = server.download(&id).await;
                let small = match got {
                    Ok(bytes) => {
                        cx.background_spawn(async move { files::small(&bytes) })
                            .await
                    }
                    Err(_) => None,
                };
                let _ = this.update(cx, |this, cx| {
                    let picture = match small {
                        Some(picture) => Picture::Ready(Arc::new(picture)),
                        None => Picture::Broken,
                    };
                    this.pictures.insert(id.clone(), picture);
                    // Its row gets the height of the picture.
                    for chat in this.chats.values() {
                        let has = |m: &Message| m.files.iter().any(|f| f.id == id);
                        if let Some(at) = chat.messages().iter().position(has) {
                            chat.list.update(cx, |l, cx| {
                                l.remeasure_items(at + 1..at + 2, cx);
                            });
                        }
                    }
                    cx.notify();
                });
            })
            .detach();
        }
    }

    fn keep(&mut self, f: &FileInfo, cx: &mut Context<Self>) {
        if matches!(self.keeping.get(&f.id), Some(Keeping::Busy)) {
            return;
        }
        let (server, id) = (self.server.clone(), f.id.clone());
        let chosen = cx.prompt_for_new_path(&files::downloads(), Some(&files::clean_name(&f.name)));
        cx.spawn(async move |this, cx| {
            let Ok(Ok(Some(path))) = chosen.await else {
                return;
            };
            let set = |state, cx: &mut AsyncApp| {
                let id = id.clone();
                let _ = this.update(cx, |this, cx| {
                    this.keeping.insert(id, state);
                    cx.notify();
                });
            };
            set(Keeping::Busy, cx);
            let done = match server.download(&id).await {
                Ok(bytes) => {
                    let to = path.clone();
                    let saved = cx.background_spawn(async move { files::save(&to, &bytes) });
                    match saved.await {
                        Ok(()) => Keeping::Done(path),
                        Err(_) => Keeping::Failed("It couldn't be saved there.".into()),
                    }
                }
                Err(e) => Keeping::Failed(e.message.into()),
            };
            set(done, cx);
        })
        .detach();
    }

    pub(super) fn file(&self, me: &Entity<Team>, f: &FileInfo) -> AnyElement {
        if f.deleted {
            return div()
                .mt_1()
                .text_sm()
                .text_color(rgb(SOFT))
                .child(format!("{} was deleted", f.name))
                .into_any_element();
        }
        let picture = match self.pictures.get(&f.id) {
            Some(Picture::Ready(picture)) => {
                let (wide, high) = files::room(picture);
                Some(
                    img(picture.clone())
                        .id(ElementId::Name(format!("picture-{}", f.id).into()))
                        .role(Aria::Image)
                        .aria_label(f.name.clone())
                        .rounded(px(10.))
                        .w(px(wide))
                        .h(px(high))
                        .max_w_full()
                        .into_any_element(),
                )
            }
            Some(Picture::Broken) => None,
            _ if is_picture(f) => Some(
                div()
                    .h(px(files::SHOWN.1))
                    .w(px(files::SHOWN.0))
                    .max_w_full()
                    .rounded(px(10.))
                    .bg(rgb(RAISED))
                    .into_any_element(),
            ),
            _ => None,
        };
        let (said, color, label, icon) = match self.keeping.get(&f.id) {
            Some(Keeping::Busy) => ("Saving".into(), SOFT, "Save", Icons::Download),
            Some(Keeping::Done(_)) => ("Saved".into(), LEAF, "Show in folder", Icons::FolderOpen),
            Some(Keeping::Failed(why)) => (why.clone(), ALARM, "Save", Icons::Download),
            None => (bytes(f.size).into(), SOFT, "Save", Icons::Download),
        };
        let (me, file) = (me.clone(), f.clone());
        div()
            .mt_1p5()
            .max_w(px(420.))
            .children(picture.map(|p| div().mb_1().child(p)))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .pl_2p5()
                    .pr_1()
                    .py_1()
                    .rounded(px(10.))
                    .border_1()
                    .border_color(rgb(LINE))
                    .text_sm()
                    .child(Icon::new(Icons::File).size(px(15.)).text_color(rgb(SOFT)))
                    .child(div().min_w_0().truncate().child(f.name.clone()))
                    .child(
                        div()
                            .flex_1()
                            .flex_shrink_0()
                            .text_color(rgb(color))
                            .child(said),
                    )
                    .child(
                        Button::new(ElementId::Name(format!("save-{}", f.id).into()))
                            .ghost()
                            .small()
                            .icon(icon)
                            .tooltip(label)
                            .accessibility_label(format!("{label}: {}", f.name))
                            .on_click(move |_, _, cx| {
                                me.update(cx, |team, cx| match team.keeping.get(&file.id) {
                                    Some(Keeping::Done(path)) if path.exists() => {
                                        cx.reveal_path(path)
                                    }
                                    _ => team.keep(&file, cx),
                                })
                            }),
                    ),
            )
            .into_any_element()
    }
}
