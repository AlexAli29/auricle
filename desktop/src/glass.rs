//! Rounded optical surfaces over the app's own soft-focus background.
//! Only the background is sampled. Text and icons stay in a sharp foreground layer.
use crate::design::Palette;
use gpui::{prelude::*, *};
use image::{Frame, RgbaImage};
use std::{collections::HashMap, sync::Arc};

#[derive(Clone, Copy, Hash, PartialEq, Eq)]
enum Layer {
    Background,
    Track(&'static str),
    Selection(&'static str),
}

#[derive(Clone, Copy, PartialEq)]
struct Surface {
    dark: bool,
    bounds: Bounds<Pixels>,
    viewport: Size<Pixels>,
    scale: f32,
    radius: f32,
}

// One texture per semantic layer, independent of how often it moves or resizes.
#[derive(Default)]
struct Surfaces(HashMap<Layer, (Surface, Arc<RenderImage>)>);
impl Global for Surfaces {}

type Color = [f32; 3];

fn mix(a: Color, b: Color, t: f32) -> Color {
    std::array::from_fn(|i| a[i] + t * (b[i] - a[i]))
}

fn pixel([r, g, b]: Color, alpha: f32) -> image::Rgba<u8> {
    // GPUI expects straight-alpha BGRA.
    image::Rgba([
        b.round() as u8,
        g.round() as u8,
        r.round() as u8,
        (255. * alpha) as u8,
    ])
}

// The same continuous field drives the background and refracted rays. Use
// normalized window coordinates so highlights stay aligned during scrolling.
fn background(dark: bool, x: f32, y: f32) -> Color {
    let (base, blue, mint, ice) = if dark {
        (
            [15., 18., 26.],
            [38., 79., 152.],
            [16., 98., 108.],
            [41., 66., 112.],
        )
    } else {
        (
            [241., 244., 249.],
            [142., 187., 250.],
            [120., 223., 221.],
            [168., 194., 253.],
        )
    };
    let spot = |u: f32, v: f32, rx: f32, ry: f32| {
        (-(((u - x) / rx).powi(2) + ((v - y) / ry).powi(2))).exp()
    };
    let tint = mix(base, blue, 0.71 * spot(0.12, -0.04, 0.57, 0.32));
    let tint = mix(tint, mint, 0.60 * spot(0.94, 0.10, 0.38, 0.23));
    mix(tint, ice, 0.53 * spot(0.64, 0.63, 0.45, 0.18))
}

// The rounded lip forms a quarter-circle in cross section. Refract the
// orthographic view ray at its normal using Snell's law (air -> glass).
fn displacement(depth: f32, lip: f32) -> f32 {
    let sin = (1. - depth / lip).clamp(0., 1.);
    let cos = (1. - sin * sin).sqrt();
    let eta = 1. / 1.48;
    let refracted_cos = (1. - eta * eta * sin * sin).sqrt();
    let lateral = sin * (refracted_cos - eta * cos);
    let normal = eta + cos * (refracted_cos - eta * cos);
    lip * (1.65 + cos) * lateral / normal
}

impl Surface {
    fn raster(&self, layer: Layer) -> Arc<RenderImage> {
        let dark = self.dark;
        let w = f32::from(self.bounds.size.width);
        let h = f32::from(self.bounds.size.height);
        let r = self.radius;
        let raised = matches!(layer, Layer::Selection(_));
        let lip = (r * 0.34).min(9.);
        let width = (w * self.scale).ceil().max(1.) as u32;
        let height = (h * self.scale).ceil().max(1.) as u32;
        let offset = |x: Pixels| (f32::from(x) * self.scale).rem_euclid(1.) / self.scale;
        let ox = offset(self.bounds.left());
        let oy = offset(self.bounds.top());
        let image = RgbaImage::from_fn(width, height, |i, j| {
            let x = (i as f32 + 0.5) * w / width as f32;
            let y = (j as f32 + 0.5) * h / height as f32;
            if layer == Layer::Background {
                let u = (f32::from(self.bounds.left()) + x) / f32::from(self.viewport.width);
                let v = (f32::from(self.bounds.top()) + y) / f32::from(self.viewport.height);
                return pixel(background(dark, u, v), 0.96);
            }
            let x = x - ox;
            let y = y - oy;
            let dx = x - 0.5 * w;
            let dy = y - 0.5 * h;
            let qx = (dx.abs() - w * 0.5 + r).max(0.);
            let qy = (dy.abs() - h * 0.5 + r).max(0.);
            let dist = (qx * qx + qy * qy).sqrt().max(0.001);
            let depth = r - dist;
            let coverage = (0.5 + depth * self.scale).clamp(0., 1.);
            if coverage == 0. {
                return image::Rgba([0; 4]);
            }
            let nx = qx * dx.signum() / dist;
            let ny = qy * dy.signum() / dist;
            let shift = displacement(depth, lip);
            let u =
                (f32::from(self.bounds.left()) + x - nx * shift) / f32::from(self.viewport.width);
            let v =
                (f32::from(self.bounds.top()) + y - ny * shift) / f32::from(self.viewport.height);
            let mut color = background(dark, u, v);
            // Tint the inner face and keep the type legible in both appearances.
            let tint = if dark { [164., 190., 220.] } else { [255.; 3] };
            let amount = match (dark, raised) {
                (true, false) => 0.065,
                (true, true) => 0.235,
                (false, false) => 0.36,
                (false, true) => 0.86,
            };
            color = mix(color, tint, amount + 0.06 * (1. - y / h));
            let facing = (0.55 * nx + 0.835 * ny).abs();
            let rim = (1. - depth.max(0.) / lip).max(0.);
            let fresnel = rim.powi(4);
            let sparkle = (0.10 + 0.76 * facing.powi(5)) * fresnel;
            let shade = (if dark { 0.17 } else { 0.095 }) * rim * (1. - fresnel);
            color = mix(color, [0.; 3], shade);
            color = mix(color, [255.; 3], sparkle);
            pixel(color, coverage * if raised { 0.88 } else { 0.62 })
        });
        Arc::new(RenderImage::new([Frame::new(image)]))
    }

    fn paint(self, layer: Layer, win: &mut Window, cx: &mut App) {
        let cache = &mut cx.default_global::<Surfaces>().0;
        if !cache.get(&layer).is_some_and(|(old, _)| *old == self) {
            let next = self.raster(layer);
            if let Some((_, old)) = cache.insert(layer, (self, next))
                && let Err(e) = win.drop_image(old)
            {
                eprintln!("Releasing glass texture: {e}");
            }
        }
        if let Err(e) = win.paint_image(
            self.bounds,
            px(0.).into(),
            cache[&layer].1.clone(),
            0,
            false,
        ) {
            eprintln!("Drawing glass texture: {e}");
        }
    }
}

pub fn backdrop(p: Palette) -> impl IntoElement {
    canvas(
        |_, _, _| (),
        move |b, _, win, cx| {
            // The field contains no high frequencies. Let the GPU interpolate it.
            if b.size.width <= px(0.) || b.size.height <= px(0.) {
                return;
            }
            let scale = (px(200.) / b.size.width.max(b.size.height).max(px(1.))).min(1.);
            Surface {
                dark: p.dark,
                // Overscan one source texel to avoid filtering adjacent atlas entries.
                bounds: b.dilate(px(1.5 / scale)),
                viewport: b.size,
                scale,
                radius: 0.,
            }
            .paint(Layer::Background, win, cx);
        },
    )
    .absolute()
    .inset_0()
}

pub fn lens(
    key: &'static str,
    b: Bounds<Pixels>,
    p: Palette,
    r: f32,
    raised: bool,
    win: &mut Window,
    cx: &mut App,
) {
    if b.size.width <= px(0.)
        || b.size.height <= px(0.)
        || !win.content_mask().bounds.intersects(&b)
    {
        return;
    }
    let layer = if raised {
        Layer::Selection(key)
    } else {
        Layer::Track(key)
    };
    Surface {
        dark: p.dark,
        bounds: b,
        viewport: win.viewport_size(),
        scale: win.scale_factor().min(2.),
        radius: r,
    }
    .paint(layer, win, cx);
}

#[cfg(test)]
mod tests {
    use super::{background, displacement};

    #[test]
    fn refraction_fades_continuously_into_the_flat_face() {
        for lip in [4., 7., 9.] {
            let edge = displacement(0., lip);
            assert!(edge > lip && edge < 2. * lip);
            let mut last = edge;
            for step in 1..=100 {
                let shift = displacement(lip * step as f32 / 100., lip);
                assert!(shift.is_finite() && shift >= 0. && shift <= last);
                last = shift;
            }
            assert_eq!(last, 0.);
            assert_eq!(displacement(lip * 2., lip), 0.);
        }
        for dark in [true, false] {
            assert_ne!(background(dark, 0.1, 0.1), background(dark, 0.9, 0.1));
        }
    }
}
