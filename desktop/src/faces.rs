//! The faces of the AI teammates: eight animals, each in the colour of its
//! role. The drawings come from the web app, through assets/faces.mjs.
use std::fmt::Write;

#[derive(Clone, Copy, Default, PartialEq, Debug)]
pub enum Mood {
    #[default]
    Idle,
    /// It waits for a yes or an answer.
    Asking,
    Failed,
}

/// Where the picture of a face is found, for `picture` below.
pub fn path(look: &str, color: &str, mood: Mood) -> String {
    format!("face/{look}/{color}/{mood:?}.svg")
}

/// The picture at such a path.
pub fn picture(path: &str) -> Option<Vec<u8>> {
    let mut parts = path.strip_prefix("face/")?.strip_suffix(".svg")?.split('/');
    let (look, color) = (parts.next()?, parts.next()?);
    let mood = match parts.next()? {
        "Asking" => Mood::Asking,
        "Failed" => Mood::Failed,
        _ => Mood::Idle,
    };
    let drawing = match look {
        "owl" => include_str!("../assets/faces/owl.svg"),
        "penguin" => include_str!("../assets/faces/penguin.svg"),
        "dino" => include_str!("../assets/faces/dino.svg"),
        "peacock" => include_str!("../assets/faces/peacock.svg"),
        "rooster" => include_str!("../assets/faces/rooster.svg"),
        "octopus" => include_str!("../assets/faces/octopus.svg"),
        "turtle" => include_str!("../assets/faces/turtle.svg"),
        // A newer server may know animals we don't.
        _ => include_str!("../assets/faces/chick.svg"),
    };
    let c = match color {
        "blue" => 0x4b9dff,
        "green" => 0x4fd07f,
        "pink" => 0xff86bd,
        "coral" => 0xff7a5c,
        "violet" => 0xa684ff,
        "teal" => 0x2fc9bd,
        _ => 0xffb52e,
    };
    let (start, rest) = drawing.split_once("<!--eyes ")?;
    let (at, end) = rest.split_once("-->")?;
    let mut at = at.split(' ').map(|n| n.parse::<f32>());
    let (y, gap, size) = (at.next()?.ok()?, at.next()?.ok()?, at.next()?.ok()?);
    let color = |hex: u32| format!("#{hex:06x}");
    let (white, black) = (0xffffff, 0x000000);
    let drawing = [start, &eyes(y, gap, size, mood), end]
        .concat()
        .replace("COLOR", &color(c))
        .replace("DEEP", &color(mix(c, black, 0.30)))
        .replace("LIGHT", &color(mix(c, white, 0.42)))
        .replace("GLOW", &color(mix(c, white, 0.32)))
        .replace("SHADE", &color(mix(c, black, 0.22)));
    Some(drawing.into_bytes())
}

const DARK: &str = "#15120f";

fn eyes(y: f32, gap: f32, size: f32, mood: Mood) -> String {
    let mut out = String::new();
    for x in [32. - gap, 32. + gap] {
        let _ = if mood == Mood::Failed {
            let d = 2. * size;
            let (x, y) = (x - size, y - size);
            write!(
                out,
                r#"<path d="M{x} {y}l{d} {d}m0 -{d}l-{d} {d}" stroke="{DARK}" stroke-width="2.6" stroke-linecap="round" fill="none"/>"#
            )
        } else {
            let r = if mood == Mood::Asking {
                size * 1.2
            } else {
                size
            };
            let (lx, ly, lr) = (x + r * 0.32, y - r * 0.35, r * 0.34);
            write!(
                out,
                r##"<circle cx="{x}" cy="{y}" r="{r}" fill="{DARK}"/><circle cx="{lx}" cy="{ly}" r="{lr}" fill="#fff"/>"##
            )
        };
    }
    out
}

/// Mixes two colours the way CSS does with `color-mix(in oklab, …)`, where a
/// darker orange stays orange and doesn't turn brown.
fn mix(a: u32, b: u32, part: f32) -> u32 {
    let (a, b) = (to_oklab(a), to_oklab(b));
    from_oklab(std::array::from_fn(|i| a[i] + (b[i] - a[i]) * part))
}

fn to_oklab(hex: u32) -> [f32; 3] {
    let [r, g, b] = [16, 8, 0].map(|shift| {
        let c = (hex >> shift & 0xff) as f32 / 255.;
        if c <= 0.04045 {
            c / 12.92
        } else {
            ((c + 0.055) / 1.055).powf(2.4)
        }
    });
    let l = (0.412_221_46 * r + 0.536_332_55 * g + 0.051_445_995 * b).cbrt();
    let m = (0.211_903_5 * r + 0.680_699_5 * g + 0.107_396_96 * b).cbrt();
    let s = (0.088_302_46 * r + 0.281_718_85 * g + 0.629_978_7 * b).cbrt();
    [
        0.210_454_26 * l + 0.793_617_8 * m - 0.004_072_047 * s,
        1.977_998_5 * l - 2.428_592_2 * m + 0.450_593_7 * s,
        0.025_904_037 * l + 0.782_771_77 * m - 0.808_675_77 * s,
    ]
}

fn from_oklab([l, a, b]: [f32; 3]) -> u32 {
    let x = (l + 0.396_337_78 * a + 0.215_803_76 * b).powi(3);
    let y = (l - 0.105_561_346 * a - 0.063_854_17 * b).powi(3);
    let z = (l - 0.089_484_18 * a - 1.291_485_5 * b).powi(3);
    let parts = [
        4.076_741_7 * x - 3.307_711_6 * y + 0.230_969_94 * z,
        -1.268_438 * x + 2.609_757_4 * y - 0.341_319_38 * z,
        -0.004_196_086_3 * x - 0.703_418_6 * y + 1.707_614_7 * z,
    ];
    parts.into_iter().fold(0, |hex, c| {
        let c = if c <= 0.003_130_8 {
            c * 12.92
        } else {
            1.055 * c.powf(1. / 2.4) - 0.055
        };
        hex << 8 | (c.clamp(0., 1.) * 255.).round() as u32
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn mixes_like_a_browser() {
        assert_eq!(mix(0x4b9dff, 0xffffff, 0.), 0x4b9dff);
        assert_eq!(mix(0x4b9dff, 0xffffff, 1.), 0xffffff);
        // color-mix(in oklab, white, black 50%) in Chrome.
        assert_eq!(mix(0xffffff, 0x000000, 0.5), 0x636363);
    }

    #[test]
    fn every_face_is_filled_in() {
        for look in [
            "chick", "owl", "penguin", "dino", "peacock", "rooster", "octopus", "turtle", "new",
        ] {
            for mood in [Mood::Idle, Mood::Asking, Mood::Failed] {
                let svg = picture(&path(look, "blue", mood)).unwrap();
                let svg = String::from_utf8(svg).unwrap();
                for mark in ["COLOR", "DEEP", "LIGHT", "GLOW", "SHADE", "eyes"] {
                    assert!(!svg.contains(mark), "{look}: {mark}");
                }
            }
        }
        assert!(picture("mark.svg").is_none());
        assert!(picture("face/owl.svg").is_none());
    }
}
