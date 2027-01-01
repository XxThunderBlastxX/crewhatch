//! The text of a message, with the same rules as the web app: a picture never
//! loads by itself, because that would tell its server who is reading, and only
//! ordinary links can be clicked.
use gpui_kit::component::text::{MarkdownExtensions, TextView};
use gpui_kit::*;
use std::sync::{Arc, OnceLock};

/// HTML in a message shows as it was typed. Made once, because new rules make
/// every text be read again.
fn rules() -> &'static MarkdownExtensions {
    static RULES: OnceLock<MarkdownExtensions> = OnceLock::new();
    RULES.get_or_init(|| MarkdownExtensions::default().raw_html(false))
}

pub fn view(id: &str, body: &SharedString) -> TextView {
    let id = ElementId::Name(format!("body-{id}").into());
    TextView::markdown(id, prepared(body))
        .selectable(true)
        .markdown_extensions(rules().clone())
        .link(|link, _| safe(&link.url).then(|| link.clone()))
        .on_link_click(|url, _, _, cx| {
            if safe(url) {
                cx.open_url(url);
            }
        })
        // Pictures were already turned into links. Should one get through,
        // this keeps it from being fetched.
        .image_source(|_| {
            ImageSource::Custom(Arc::new(|_, _| {
                Some(Err(ImageCacheError::Asset("pictures don't load".into())))
            }))
        })
}

fn safe(url: &str) -> bool {
    let url = url.to_ascii_lowercase();
    ["http://", "https://", "mailto:"]
        .iter()
        .any(|s| url.starts_with(s))
}

/// Turns `![a chart](https://…)` into `[a chart](https://…)`, and keeps lines
/// apart as they were written, which Markdown does only for lines that end with
/// two spaces. Code stays as it is.
fn prepared(body: &SharedString) -> SharedString {
    if !body.contains("![") && !body.contains('\n') {
        return body.clone();
    }
    let mut out = String::with_capacity(body.len());
    // The fence that opened the code block we are in.
    let mut fence: Option<(char, usize)> = None;
    for line in body.split_inclusive('\n') {
        let start = line.trim_start_matches([' ', '>', '\t']);
        let first = start.chars().next().unwrap_or(' ');
        let marks = start.chars().take_while(|c| *c == first).count();
        let is_fence = matches!(first, '`' | '~') && marks >= 3;
        match fence {
            Some((c, n)) => {
                if is_fence && c == first && marks >= n && start[marks..].trim().is_empty() {
                    fence = None;
                }
                out.push_str(line);
            }
            None if is_fence && !(first == '`' && start[marks..].contains('`')) => {
                fence = Some((first, marks));
                out.push_str(line);
            }
            None => {
                let text = line.trim_end_matches(['\n', '\r']);
                pictures_in_line(text, &mut out);
                let end = &line[text.len()..];
                if !end.is_empty() && !text.trim().is_empty() && !text.ends_with(['\\', ' ']) {
                    out.push_str("  ");
                }
                out.push_str(end);
            }
        }
    }
    out.into()
}

fn pictures_in_line(line: &str, out: &mut String) {
    let mut rest = line;
    while let Some(at) = rest.find(['`', '!', '\\']) {
        out.push_str(&rest[..at]);
        rest = &rest[at..];
        if rest.starts_with('`') {
            let n = rest.len() - rest.trim_start_matches('`').len();
            // Code ends at the next run of as many backticks.
            let mut end = n;
            let mut from = n;
            while let Some(next) = rest[from..].find('`') {
                let next = from + next;
                let run = rest[next..].len() - rest[next..].trim_start_matches('`').len();
                from = next + run;
                if run == n {
                    end = from;
                    break;
                }
            }
            out.push_str(&rest[..end]);
            rest = &rest[end..];
        } else if rest.starts_with("![") {
            // Without a description there would be nothing to click.
            if rest[2..].starts_with(']') {
                out.push_str("[Picture");
            } else {
                out.push('[');
            }
            rest = &rest[2..];
        } else {
            let n = 1 + rest[1..].chars().next().map_or(0, char::len_utf8);
            let n = if rest.starts_with('\\') { n } else { 1 };
            out.push_str(&rest[..n]);
            rest = &rest[n..];
        }
    }
    out.push_str(rest);
}

#[cfg(test)]
mod tests {
    // Not everything from above, because GPUI brings its own #[test].
    use super::{prepared, safe};

    #[test]
    fn pictures_become_links() {
        for (from, to) in [
            (
                "see ![a chart](https://x.example/a.png) ok",
                "see [a chart](https://x.example/a.png) ok",
            ),
            (
                "![](https://x.example/a.png)",
                "[Picture](https://x.example/a.png)",
            ),
            ("![one][r] ![two][r]", "[one][r] [two][r]"),
            ("`![a](b)` ![a](b)", "`![a](b)` [a](b)"),
            ("``x ` ![a](b)`` ![a](b)", "``x ` ![a](b)`` [a](b)"),
            ("`open ![a](b)", "`open [a](b)"),
            (
                "```\n![a](b)\n```\n![a](b)\n",
                "```\n![a](b)\n```\n[a](b)  \n",
            ),
            (
                "~~~md\n```\n![a](b)\n~~~\n![a](b)",
                "~~~md\n```\n![a](b)\n~~~\n[a](b)",
            ),
            ("हिंदी! ![चित्र](b)", "हिंदी! [चित्र](b)"),
            (r"\![a](b)", r"\![a](b)"),
            (r"\é ![a](b)", r"\é [a](b)"),
            ("no pictures!", "no pictures!"),
            ("one\ntwo\n\nthree", "one  \ntwo  \n\nthree"),
            ("one\r\ntwo", "one  \r\ntwo"),
            ("one\\\ntwo", "one\\\ntwo"),
            ("a\n```\none\ntwo\n```", "a  \n```\none\ntwo\n```"),
        ] {
            assert_eq!(prepared(&from.into()).as_ref(), to, "{from}");
        }
    }

    #[test]
    fn only_ordinary_links() {
        assert!(safe("https://a.example") && safe("HTTP://a.example") && safe("mailto:a@b.c"));
        for url in [
            "javascript:alert(1)",
            "file:///etc/passwd",
            "/w/1",
            "ssh://a",
            "data:text/html,x",
        ] {
            assert!(!safe(url), "{url}");
        }
    }
}
