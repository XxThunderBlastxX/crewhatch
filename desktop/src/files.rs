//! Files on this computer: reading one to send, keeping one that was sent, and
//! making a small version of a picture to show.
use gpui_kit::RenderImage;
use image::metadata::Orientation;
use image::{DynamicImage, Frame, ImageDecoder, ImageFormat, ImageReader, Limits};
use std::io::Cursor;
use std::path::{Path, PathBuf};

/// The same limits as the server, so nobody waits for an upload it refuses.
pub const MOST_FILES: usize = 10;
pub const MOST_BYTES: u64 = 25 << 20;
pub const TOO_LARGE: &str = "Files can be up to 25 MB.";

pub fn read(path: &Path) -> Result<Vec<u8>, String> {
    const ODD: &str = "This file can't be opened.";
    let about = std::fs::metadata(path).map_err(|_| ODD)?;
    if about.is_dir() {
        return Err("Folders can't be sent. Pack it into a zip file first.".into());
    }
    if about.len() > MOST_BYTES {
        return Err(TOO_LARGE.into());
    }
    if about.len() == 0 {
        return Err("This file is empty.".into());
    }
    Ok(std::fs::read(path).map_err(|_| ODD)?)
}

/// A copied picture as a file people can open. Windows and older Mac apps copy
/// kinds that browsers don't show, so those become PNG.
pub fn copied(image: &gpui_kit::Image) -> Option<Vec<u8>> {
    use gpui_kit::ImageFormat as Copied;
    match image.format {
        Copied::Png | Copied::Jpeg | Copied::Webp | Copied::Gif => Some(image.bytes.clone()),
        Copied::Bmp | Copied::Tiff => {
            let mut png = Cursor::new(vec![]);
            let (picture, _) = decode(&image.bytes)?;
            picture.write_to(&mut png, ImageFormat::Png).ok()?;
            Some(png.into_inner())
        }
        _ => None,
    }
}

fn decode(bytes: &[u8]) -> Option<(DynamicImage, Orientation)> {
    let mut reader = ImageReader::new(Cursor::new(bytes))
        .with_guessed_format()
        .ok()?;
    // A tiny file can claim to be a huge picture and fill the memory.
    let mut limits = Limits::default();
    limits.max_image_width = Some(20_000);
    limits.max_image_height = Some(20_000);
    limits.max_alloc = Some(400 << 20);
    reader.limits(limits);
    let mut decoder = reader.into_decoder().ok()?;
    let turned = decoder.orientation().unwrap_or(Orientation::NoTransforms);
    Some((DynamicImage::from_decoder(decoder).ok()?, turned))
}

/// How much room a picture gets in a message. Twice as many pixels are kept,
/// for sharp screens.
pub const SHOWN: (f32, f32) = (360., 240.);

/// The picture, small enough to keep many of them, and never larger than it is.
pub fn small(bytes: &[u8]) -> Option<RenderImage> {
    let (mut picture, turned) = decode(bytes)?;
    let (wide, high) = (SHOWN.0 as u32 * 2, SHOWN.1 as u32 * 2);
    // Turned only when it is small, which is quicker. Until then a quarter
    // turn swaps the sides.
    let side = matches!(
        turned,
        Orientation::Rotate90
            | Orientation::Rotate270
            | Orientation::Rotate90FlipH
            | Orientation::Rotate270FlipH
    );
    let (wide, high) = if side { (high, wide) } else { (wide, high) };
    if picture.width() > wide || picture.height() > high {
        picture = picture.thumbnail(wide, high);
    }
    picture.apply_orientation(turned);
    let mut pixels = picture.into_rgba8();
    // GPUI wants blue first.
    for p in pixels.pixels_mut() {
        p.0.swap(0, 2);
    }
    Some(RenderImage::new(vec![Frame::new(pixels)]))
}

/// The size a picture shows at: whole, and never larger than it is.
pub fn room(picture: &RenderImage) -> (f32, f32) {
    let size = picture.size(0);
    let (wide, high) = (size.width.0 as f32, size.height.0 as f32);
    let scale = (SHOWN.0 / wide).min(SHOWN.1 / high).min(1.);
    (wide * scale, high * scale)
}

/// A name from someone else, made safe to suggest for a file here.
pub fn clean_name(name: &str) -> String {
    let name: String = name
        .chars()
        .map(|c| match c {
            '/' | '\\' | ':' | '*' | '?' | '"' | '<' | '>' | '|' => '-',
            c if c.is_control() => '-',
            c => c,
        })
        .collect();
    // A leading dot would hide it.
    match name.trim().trim_start_matches('.').trim_end_matches('.') {
        "" => "file".into(),
        name => name.into(),
    }
}

/// Where downloads go, or the home folder if there is no such place.
pub fn downloads() -> PathBuf {
    let home = std::env::home_dir().unwrap_or_default();
    let downloads = home.join("Downloads");
    if downloads.is_dir() { downloads } else { home }
}

/// Saves a file and tells the system it came from someone else, as a browser
/// does, so the system warns before running it.
pub fn save(path: &Path, bytes: &[u8]) -> std::io::Result<()> {
    std::fs::write(path, bytes)?;
    if cfg!(target_os = "macos") {
        let now = jiff::Timestamp::now().as_second();
        let _ = std::process::Command::new("/usr/bin/xattr")
            .args(["-w", "com.apple.quarantine"])
            .arg(format!("0081;{now:x};Crewhatch;"))
            .arg(path)
            .status();
    } else if cfg!(windows) {
        let mut note = path.as_os_str().to_owned();
        note.push(":Zone.Identifier");
        let _ = std::fs::write(note, "[ZoneTransfer]\r\nZoneId=3\r\n");
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use image::{RgbaImage, codecs::png::PngEncoder};

    #[test]
    fn names() {
        for (from, to) in [
            ("report.pdf", "report.pdf"),
            ("../../.ssh/config", "-..-.ssh-config"),
            (".bashrc", "bashrc"),
            ("a:b\\c\n.txt", "a-b-c-.txt"),
            ("रिपोर्ट.pdf", "रिपोर्ट.pdf"),
            (" .. ", "file"),
        ] {
            assert_eq!(clean_name(from), to, "{from}");
        }
    }

    #[test]
    fn pictures_get_small() {
        let png = |w, h| {
            let mut out = vec![];
            let red = RgbaImage::from_pixel(w, h, image::Rgba([255, 0, 0, 255]));
            red.write_with_encoder(PngEncoder::new(&mut out)).unwrap();
            out
        };
        let size = |w, h| {
            let s = small(&png(w, h)).unwrap().size(0);
            (s.width.0, s.height.0)
        };
        assert_eq!(size(2000, 100), (720, 36));
        assert_eq!(size(100, 2000), (24, 480));
        assert_eq!(size(40, 30), (40, 30), "never larger");
        let shown = |w, h| room(&small(&png(w, h)).unwrap());
        assert_eq!(shown(2000, 1000), (360., 180.));
        assert_eq!(shown(40, 30), (40., 30.));
        let picture = small(&png(1, 1)).unwrap();
        assert_eq!(picture.as_bytes(0).unwrap(), [0, 0, 255, 255]);
        assert!(small(b"not a picture").is_none());
    }

    #[test]
    fn a_huge_claim_is_refused() {
        let mut png = vec![];
        RgbaImage::new(1, 1)
            .write_with_encoder(PngEncoder::new(&mut png))
            .unwrap();
        // The width and height come right after the header's name.
        png[16..24].copy_from_slice(&[0, 1, 0, 0, 0, 1, 0, 0]);
        assert!(small(&png).is_none());
    }

    #[test]
    fn reads_and_saves() {
        let dir = std::env::temp_dir().join(format!("crewhatch-{}", uuid::Uuid::new_v4()));
        std::fs::create_dir(&dir).unwrap();
        let path = dir.join("a b.txt");
        save(&path, b"hi").unwrap();
        assert_eq!(read(&path).unwrap(), b"hi");
        assert!(read(&dir).unwrap_err().starts_with("Folders"));
        std::fs::write(&path, b"").unwrap();
        assert!(read(&path).unwrap_err().contains("empty"));
        let big = std::fs::File::create(&path).unwrap();
        big.set_len(MOST_BYTES + 1).unwrap();
        assert_eq!(read(&path).unwrap_err(), TOO_LARGE);
        assert!(read(&dir.join("none")).is_err());
        std::fs::remove_dir_all(dir).unwrap();
    }
}
