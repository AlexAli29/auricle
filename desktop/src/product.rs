//! The offline renderer uses millimetres with +Y up. Keep the seam and the two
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
    width: f32,
    dark: bool,
    ears: [Ear; 2],
    lid: Option<f32>,
    led: Option<bool>,
}

#[allow(clippy::too_many_arguments)]
pub fn product(
    width: f32,
    lid: f32,
    left: f32,
    right: f32,
    left_worn: f32,
    right_worn: f32,
    dark: bool,
    led: Option<bool>,
) -> impl IntoElement {
    let ear = |out: f32, worn: f32| Ear {
        out: out.clamp(0., 1.),
        worn: worn.clamp(0., 1.),
    };
    Product {
        width,
        dark,
        ears: [ear(left, left_worn), ear(right, right_worn)],
        lid: Some(lid.clamp(0., 1.)),
        led,
    }
}

/// Neutral catalogue view when the daemon has no reliable placement.
pub fn illustration(width: f32, dark: bool) -> impl IntoElement {
    pair(width, dark, [0.; 2], [1.; 2])
}

pub fn pair(width: f32, dark: bool, worn: [f32; 2], out: [f32; 2]) -> impl IntoElement {
    Product {
        width,
        dark,
        ears: std::array::from_fn(|i| Ear {
            out: out[i].clamp(0., 1.),
            worn: worn[i].clamp(0., 1.),
        }),
        lid: None,
        led: None,
    }
}

fn ease(from: f32, to: f32, value: f32) -> f32 {
    let t = ((value - from) / (to - from)).clamp(0., 1.);
    t * t * (3. - 2. * t)
}

// Atlas tiles span 36 mm, with 12 mm above the ear origin.
const EAR_SIZE: f32 = 36.;
const EAR_OFFSET: f32 = EAR_SIZE / 2. - 12.;
const SEAT_X: f32 = 16.95;

struct Pose {
    x: f32,
    y: f32,
    angle: f32,
    scale: f32,
}

impl Ear {
    fn pose(self, lid: f32) -> Pose {
        let extend = ease(0.34, 0.96, self.out);
        let lift = ease(0., 0.38, self.out);
        let settle = ease(0.64, 1., self.out);
        let worn = self.worn * extend;
        // Move vertically until the stem clears its seat. With a closed
        // case the ear instead emerges from behind the closed silhouette.
        Pose {
            x: SEAT_X + (51. - SEAT_X) * extend + 0.65 * worn,
            y: 4.33 + lid * 19.1 * (lift - settle) + 4.8 * extend + 5.8 * worn * settle,
            angle: 0.59 * extend + 0.41 * worn,
            scale: 1. + 0.07 * worn,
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

        // Start all three async loads together. Never flash a bare lid or
        // empty case while the matching ear atlas is still decoding.
        let mut load = |name: &'static str, columns, rows| {
            let key = Resource::Embedded(name.into());
            window
                .use_asset::<ImgResourceLoader>(&key, cx)?
                .ok()
                .map(|image| Atlas {
                    image,
                    columns,
                    rows,
                })
        };
        let (Some(case), Some(cover), Some(buds)) = (
            load("product/case.webp", 1, 3),
            load("product/lid.webp", 4, 10),
            load("product/buds.webp", 4, 6),
        ) else {
            return stage;
        };

        let shadow = if self.dark { 0.72 } else { 0.33 };
        let centre = w * 0.5;
        let Some(lid) = self.lid else {
            for (index, side) in [-1., 1.].into_iter().enumerate() {
                let e = self.ears[index];
                let x = centre + side * w * (0.22 + 0.05 * e.out);
                let y = w * (0.326 - 0.048 * e.out - 0.026 * e.worn);
                let frame = (5. + 3. * e.out + 3. * e.worn).round() as usize;
                let scale = w * (0.43 + 0.11 * e.out);
                stage = stage
                    .child(
                        case.cell(2, x - side * w * 0.035, w * 0.538, w * 0.44, w * 0.104)
                            .opacity(shadow),
                    )
                    .child(
                        buds.cell(index * 12 + frame, x, y, scale, scale)
                            .opacity(0.45 + 0.55 * e.out),
                    );
            }
            return stage;
        };

        let spread = self.ears[0].out.max(self.ears[1].out);
        let unit = w / (108. + 24. * ease(0., 0.61, spread));
        let seam = w * 0.3 - (6. - 3.4 * lid) * unit;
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
            let pose = ear.pose(lid);
            let side = if index == 0 { -1. } else { 1. };
            let x = centre + side * pose.x * unit;
            let size = EAR_SIZE * unit * pose.scale;
            let y = seam + (EAR_OFFSET * pose.scale - pose.y) * unit;
            let frame = index * 12 + (pose.angle * 11.).round() as usize;
            stage = stage
                .child(
                    case.cell(
                        2,
                        x - side * unit * 4. * pose.angle,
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
        for i in 0..=100 {
            let out = i as f32 / 100.;
            for worn in [0., 0.5, 1.] {
                let pose = Ear { out, worn }.pose(1.);
                // The longest projected stem occurs partway through the turn.
                if (18.0..38.).contains(&pose.x) {
                    assert!(pose.y > 23.3 * pose.scale, "stem crosses case at {out}");
                }
                let seam = 0.3 * (108. + 24. * ease(0., 0.61, out)) - 2.6;
                assert!(pose.y + 9.5 * pose.scale < seam, "cropped at {out}");
            }
        }
    }
}
