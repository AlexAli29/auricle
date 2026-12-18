//! The offline renderer uses normalized units with +Y up. Keep the seam and the two
//! ear centres registered across all layers, including fractional UI scales.
use gpui::{
    App, Div, ImgResourceLoader, IntoElement, ParentElement, RenderImage, RenderOnce, Resource,
    Styled, Window, div, img, px, rgb,
};
use std::sync::Arc;

struct Atlas {
    image: Arc<RenderImage>,
    columns: usize,
    rows: usize,
}

impl Atlas {
    fn cell(&self, frame: usize, x: f32, y: f32, w: f32, h: f32) -> Div {
        debug_assert!(frame < self.columns * self.rows);
        div()
            .absolute()
            .left(px(x - w * 0.5))
            .top(px(y - h * 0.5))
            .w(px(w))
            .h(px(h))
            .overflow_hidden()
            .child(
                img(self.image.clone())
                    .absolute()
                    .left(px(-((frame % self.columns) as f32) * w))
                    .top(px(-((frame / self.columns) as f32) * h))
                    .w(px(self.columns as f32 * w))
                    .h(px(self.rows as f32 * h)),
            )
    }
}

#[derive(Clone, Copy)]
struct Ear {
    out: f32,
    worn: f32,
}

#[derive(IntoElement)]
struct Product {
    art: &'static str,
    width: f32,
    dark: bool,
    ears: [Ear; 2],
    lid: Option<f32>,
    led: Option<bool>,
}

pub fn product(
    art: &'static str,
    width: f32,
    dark: bool,
    worn: [f32; 2],
    out: [f32; 2],
    lid: Option<f32>,
    led: Option<bool>,
) -> impl IntoElement {
    Product {
        art,
        width,
        dark,
        ears: std::array::from_fn(|i| Ear {
            out: out[i].clamp(0., 1.),
            worn: worn[i].clamp(0., 1.),
        }),
        lid: lid.map(|v| v.clamp(0., 1.)),
        led,
    }
}

pub fn illustration(art: &'static str, width: f32, dark: bool) -> impl IntoElement {
    product(art, width, dark, [0.; 2], [1.; 2], None, None)
}

fn ease(from: f32, to: f32, value: f32) -> f32 {
    let t = ((value - from) / (to - from)).clamp(0., 1.);
    t * t * (3. - 2. * t)
}

// All tiles start 12 units above the ear origin. The longer stems on
// AirPods 1/2 need both a larger tile and more clearance during extraction.
#[derive(Clone, Copy)]
struct Layout {
    seat: f32,
    outside: f32,
    long_stem: bool,
}

impl Layout {
    fn for_art(art: &str) -> Self {
        let (seat, outside) = match art {
            "classic" => (9.4, 45.),
            "open3" => (14.1, 47.),
            "open" => (13., 46.),
            "pro" => (16.4, 51.),
            _ => (16.95, 51.),
        };
        Self {
            seat,
            outside,
            long_stem: art == "classic",
        }
    }

    // Frame the lift of the first bud. The camera stays still as the
    // second bud rises instead of zooming in and out with every extraction.
    fn framing(self, spread: f32, lid: f32) -> (f32, f32) {
        let zoom = ease(0., if self.long_stem { 0.38 } else { 0.61 }, spread);
        let span = 108. + 24. * zoom;
        let extra = if self.long_stem {
            1.95 * zoom * lid
        } else {
            0.
        };
        let offset = 6. - 3.4 * lid - extra;
        (span, offset)
    }
}

// Horizontal distance from the head centre to the contact in the two
// exposed views. Left and right stems follow different arcs.
fn classic_foot(index: usize, worn: f32) -> f32 {
    (if index == 0 { 6.55 } else { 5.4 }) + 2.75 * worn
}

struct Pose {
    x: f32,
    y: f32,
    angle: f32,
    scale: f32,
}

impl Ear {
    fn pose(self, lid: f32, layout: Layout) -> Pose {
        let extend = ease(0.34, 0.96, self.out);
        let lift = ease(0., 0.38, self.out);
        let settle = ease(0.64, 1., self.out);
        let worn = self.worn * extend;
        let rise = if layout.long_stem {
            26.2 * lid * (lift - settle) + 4.8 * settle
        } else {
            19.1 * lid * (lift - settle) + 4.8 * extend
        };
        // Move vertically until the stem clears its seat. With a closed
        // case the ear instead emerges from behind the closed silhouette.
        Pose {
            x: layout.seat + (layout.outside - layout.seat) * extend + 0.65 * worn,
            y: 4.33 + rise + 5.8 * worn * settle,
            angle: 0.59 * extend + 0.41 * worn,
            scale: 1. + settle * (0.11 + 0.06 * worn),
        }
    }
}

impl RenderOnce for Product {
    fn render(self, window: &mut Window, cx: &mut App) -> impl IntoElement {
        let w = self.width;
        let mut stage = div()
            .relative()
            .flex_none()
            .w(px(w))
            .h(px(w * 0.6))
            .overflow_hidden();

        if self.art == "max" {
            let size = w * 0.64;
            let height = size * 54. / 56.;
            return stage.child(
                img("product/max.webp")
                    .absolute()
                    .left(px((w - size) * 0.5))
                    .top(px((w * 0.6 - height) * 0.5))
                    .w(px(size))
                    .h(px(height)),
            );
        }
        let prefix = if self.art == "pro3" {
            String::new()
        } else {
            format!("{}-", self.art)
        };
        // Start all three async loads together. Never flash a bare lid or
        // empty case while the matching ear atlas is still decoding.
        let mut load = |name: &'static str, columns, rows| {
            let key = Resource::Embedded(format!("product/{prefix}{name}.webp").into());
            window
                .use_asset::<ImgResourceLoader>(&key, cx)?
                .ok()
                .map(|image| Atlas {
                    image,
                    columns,
                    rows,
                })
        };
        let (Some(case), Some(cover), Some(buds)) =
            (load("case", 1, 3), load("lid", 4, 10), load("buds", 4, 6))
        else {
            return stage;
        };

        let shadow = if self.dark { 0.72 } else { 0.33 };
        let centre = w * 0.5;
        let Some(lid) = self.lid else {
            for (index, side) in [-1., 1.].into_iter().enumerate() {
                let e = self.ears[index];
                let spacing = match self.art {
                    "classic" => 0.14 + 0.02 * e.out,
                    "open" | "open3" => 0.17 + 0.036 * e.out,
                    _ => 0.195 + 0.035 * e.out,
                };
                let x = centre + side * w * spacing;
                let y = w * (0.326 - 0.048 * e.out - 0.026 * e.worn);
                let frame = (6. + e.out + 4. * e.worn).round() as usize;
                let scale = w * (0.43 + 0.125 * e.out);
                let toe = match self.art {
                    "classic" => -(classic_foot(index, e.worn) / 44.),
                    "open" | "open3" => 0.10 - 0.28 * e.worn,
                    _ => 0.064 - 0.19 * e.worn,
                };
                let shadow_x = x + side * scale * toe;
                stage = stage
                    .child(
                        case.cell(2, shadow_x, w * 0.538, w * 0.44, w * 0.104)
                            .opacity(shadow),
                    )
                    .child(
                        buds.cell(index * 12 + frame, x, y, scale, scale)
                            .opacity(0.45 + 0.55 * e.out),
                    );
            }
            return stage;
        };

        let layout = Layout::for_art(self.art);
        let tile = if layout.long_stem { 44. } else { 36. };
        let spread = self.ears[0].out.max(self.ears[1].out);
        let (span, offset) = layout.framing(spread, lid);
        let unit = w / span;
        let seam = w * 0.3 - offset * unit;
        let angle = (lid * 29.).round() as usize;
        let cover_layer = |i| cover.cell(i, centre, seam - 12. * unit, 66. * unit, 30. * unit);
        let case_layer = |i| case.cell(i, centre, seam + 15. * unit, 66. * unit, 36. * unit);
        stage = stage
            .child(
                case.cell(2, centre, seam + 30.2 * unit, 90. * unit, 20. * unit)
                    .opacity(shadow),
            )
            .child(cover_layer(angle))
            .child(case_layer(0));

        for (index, ear) in self.ears.into_iter().enumerate() {
            let pose = ear.pose(lid, layout);
            let side = if index == 0 { -1. } else { 1. };
            let x = centre + side * pose.x * unit;
            let size = tile * unit * pose.scale;
            let y = seam + ((tile * 0.5 - 12.) * pose.scale - pose.y) * unit;
            let frame = index * 12 + (pose.angle * 11.).round() as usize;
            let shadow_x = if layout.long_stem {
                x - side * unit * pose.scale * classic_foot(index, ear.worn)
            } else {
                x - side * unit * 4. * pose.angle
            };
            stage = stage
                .child(
                    case.cell(
                        2,
                        shadow_x,
                        seam + 30. * unit,
                        unit * (37. + pose.y),
                        unit * (10. + pose.y * 0.4),
                    )
                    .opacity(shadow * (0.78 - 0.022 * pose.y) * ease(0.55, 1., ear.out)),
                )
                .child(buds.cell(frame, x, y, size, size));
        }
        stage = stage.child(case_layer(1));
        if angle < 10 {
            stage = stage.child(cover_layer(angle + 30));
        }
        if let Some(charged) = self.led {
            let tint = rgb(if charged { 0x28d573 } else { 0xff991c });
            for (radius, opacity) in [(2.2, 0.09), (1.35, 0.22), (0.76, 1.)] {
                stage = stage.child(
                    div()
                        .absolute()
                        .left(px(centre - radius * unit))
                        .top(px(seam + (10.96 - radius) * unit))
                        .size(px(2. * radius * unit))
                        .rounded_full()
                        .bg(tint)
                        .opacity(opacity),
                );
            }
        }
        stage
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn extraction_clears_the_lip_before_travelling_sideways() {
        for (art, edge) in [
            ("classic", 27.),
            ("open", 33.),
            ("open3", 35.),
            ("pro", 38.),
            ("pro3", 38.),
        ] {
            let layout = Layout::for_art(art);
            let stem = if art == "classic" { 29.6 } else { 23.3 };
            for i in 0..=100 {
                let out = i as f32 / 100.;
                for worn in [0., 0.5, 1.] {
                    let ear = Ear { out, worn };
                    let pose = ear.pose(1., layout);
                    // The longest projected stem occurs partway through the turn.
                    if (layout.seat + 1.0..edge).contains(&pose.x) {
                        assert!(
                            pose.y > stem * pose.scale,
                            "{art} stem crosses case at {out}"
                        );
                    }
                    let (span, offset) = layout.framing(out, 1.);
                    let seam = 0.3 * span - offset;
                    let crown = if layout.long_stem { 7.7 } else { 9.5 };
                    assert!(pose.y + crown * pose.scale < seam, "{art} cropped at {out}");
                    assert!(
                        seam + stem * pose.scale - pose.y < 0.6 * span,
                        "{art} clipped stem at {out}"
                    );
                }
            }
        }
    }
}
