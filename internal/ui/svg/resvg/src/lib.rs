//! fazai's SVG renderer: resvg behind four functions, compiled to WebAssembly without a single
//! import. It can't open a file, a socket or a clock; the Go side bounds its memory and its time.

use resvg::{tiny_skia, usvg};

struct State {
    fonts: usvg::fontdb::Database,
    out: Vec<u8>,
}

static mut STATE: Option<State> = None;

fn state() -> &'static mut State {
    // One thread, and no function here calls another export.
    unsafe {
        (*std::ptr::addr_of_mut!(STATE)).get_or_insert_with(|| State {
            fonts: usvg::fontdb::Database::new(),
            out: Vec::new(),
        })
    }
}

/// Room for `n` bytes that `font` or `render` takes over.
#[no_mangle]
pub extern "C" fn room(n: usize) -> *mut u8 {
    Box::into_raw(vec![0u8; n].into_boxed_slice()) as *mut u8
}

unsafe fn take(p: *mut u8, n: usize) -> Vec<u8> {
    Box::from_raw(std::ptr::slice_from_raw_parts_mut(p, n)).into_vec()
}

/// Adds a font file. The first of kind 0, 1 and 2 stands for sans-serif, serif and monospace.
#[no_mangle]
pub extern "C" fn font(p: *mut u8, n: usize, kind: u32) {
    let data = unsafe { take(p, n) };
    let db = &mut state().fonts;
    let before = db.len();
    db.load_font_data(data);
    let Some(name) = db.faces().nth(before).and_then(|f| f.families.first()).map(|f| f.0.clone()) else {
        return;
    };
    match kind {
        0 => db.set_sans_serif_family(name),
        1 => db.set_serif_family(name),
        2 => db.set_monospace_family(name),
        _ => {}
    }
}

/// Draws an SVG as large as fits in `w`×`h`. The answer is 0 when it can't be, or the place of
/// the width, the height and the pixels, premultiplied RGBA.
#[no_mangle]
pub extern "C" fn render(p: *mut u8, n: usize, w: u32, h: u32) -> *const u8 {
    let data = unsafe { take(p, n) };
    let st = state();
    let fonts = std::mem::take(&mut st.fonts);
    let fonts = usvg::FontdbResolver::new(move || fonts);
    let mut from = usvg::Resolvers::default();
    // Pictures inside the file are fine; anything it only points at isn't looked for.
    from.image_href.resolve_string = Box::new(|_, _, _| None);
    from.font = &fonts;
    let Ok(tree) = usvg::Tree::from_data(&data, &usvg::Options::default(), &from) else {
        return std::ptr::null();
    };
    let size = tree.size();
    let scale = (w as f32 / size.width()).min(h as f32 / size.height());
    let ow = ((size.width() * scale).round() as u32).clamp(1, w.max(1));
    let oh = ((size.height() * scale).round() as u32).clamp(1, h.max(1));
    let Some(mut map) = tiny_skia::Pixmap::new(ow, oh) else {
        return std::ptr::null();
    };
    let to = tiny_skia::Transform::from_scale(ow as f32 / size.width(), oh as f32 / size.height());
    resvg::render(&tree, to, &mut map.as_mut());
    st.out.clear();
    st.out.reserve_exact(8 + map.data().len());
    st.out.extend_from_slice(&ow.to_le_bytes());
    st.out.extend_from_slice(&oh.to_le_bytes());
    st.out.extend_from_slice(map.data());
    st.out.as_ptr()
}
