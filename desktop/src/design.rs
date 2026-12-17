use gpui::{prelude::*, *};
use std::f32::consts::{FRAC_PI_2, TAU};

#[derive(Clone, Copy)]
pub struct Palette {
    pub dark: bool,
    pub solid: bool,
    pub text: u32,
    pub muted: u32,
    pub blue: u32,
    pub green: u32,
    pub base: u32,
    pub surface: u32,
    pub track: u32,
    pub line: u32,
    pub pink: u32,
}
impl Palette {
    pub fn new(dark: bool, solid: bool) -> Self {
        if dark {
            Self {
                dark,
                solid,
                text: 0xf4f6fb,
                muted: 0xa8b3c6,
                blue: 0x82b9ff,
                green: 0x48de98,
                base: 0x10141d,
                surface: 0x212735,
                track: 0x343d50,
                line: 0x394152,
                pink: 0xff6385,
            }
        } else {
            Self {
                dark,
                solid,
                text: 0x192335,
                muted: 0x53617a,
                blue: 0x145eda,
                green: 0x058953,
                base: 0xeef2f8,
                surface: 0xffffff,
                track: 0xdce4ef,
                line: 0xd8e1ee,
                pink: 0xd62c58,
            }
        }
    }
    pub fn selection(self, angle: f32) -> Background {
        if self.solid {
            return rgb(self.surface).into();
        }
        let (top, bottom) = if self.dark {
            (0x435273, 0x293853)
        } else {
            (0xffffff, 0xf3f8ff)
        };
        linear_gradient(
            angle,
            linear_color_stop(rgb(top), 0.),
            linear_color_stop(rgb(bottom), 1.),
        )
    }
    pub fn glass(self, angle: f32) -> Div {
        let color = if self.dark { 0x383f4fd8 } else { 0xffffffdf };
        let bottom = if self.dark { 0x1a202dec } else { 0xe2eaf6ee };
        let rim = if self.dark { 0xffffff31 } else { 0xfffffff0 };
        let base = div()
            .rounded(px(22.))
            .border_1()
            .border_color(rgb(self.line));
        if self.solid {
            return base.bg(rgb(self.surface));
        }
        base.bg(linear_gradient(
            angle,
            linear_color_stop(rgba(color), 0.),
            linear_color_stop(rgba(bottom), 1.),
        ))
        .border_color(rgba(rim))
        .shadow(vec![BoxShadow {
            color: rgba(0x0d23501a).into(),
            offset: point(px(0.), px(5.)),
            blur_radius: px(18.),
            spread_radius: px(-4.),
        }])
    }
    pub fn group(self) -> Div {
        col()
            .w_full()
            .flex_none()
            .rounded(px(22.))
            .bg(rgb(self.surface))
            .px(px(18.))
            .py(px(6.))
    }
    pub fn description(self, text: impl Into<SharedString>) -> Div {
        div()
            .text_size(px(13.))
            .line_height(px(19.))
            .text_color(rgb(self.muted))
            .child(text.into())
    }
    pub fn item(self, label: impl Into<SharedString>, tail: impl IntoElement) -> Div {
        row()
            .w_full()
            .min_h(px(46.))
            .py(px(6.))
            .gap(px(9.))
            .justify_between()
            .child(div().flex_1().child(label.into()))
            .child(tail)
    }
    pub fn heading(self, label: impl Into<SharedString>) -> Div {
        div()
            .w_full()
            .mt(px(5.))
            .px(px(12.))
            .text_size(px(15.))
            .font_weight(FontWeight::SEMIBOLD)
            .child(label.into())
    }
}

pub fn row() -> Div {
    div().flex().flex_row().items_center()
}
pub fn col() -> Div {
    div().flex().flex_col()
}
pub fn icon(name: &str, n: f32, color: u32) -> impl IntoElement {
    svg()
        .path(format!("icons/{name}.svg"))
        .size(px(n))
        .flex_none()
        .text_color(rgb(color))
}
pub fn button(
    id: impl Into<SharedString>,
    body: impl IntoElement,
    p: Palette,
    active: bool,
) -> Stateful<Div> {
    row()
        .id(id.into())
        .min_h(px(32.))
        .px(px(12.))
        .gap(px(6.))
        .rounded_full()
        .justify_center()
        .bg(rgb(if active { 0x1768dc } else { p.track }))
        .text_color(rgb(if active { 0xffffff } else { p.text }))
        .text_size(px(13.))
        .font_weight(FontWeight::MEDIUM)
        .cursor_pointer()
        .hover(|s| s.bg(rgb(if active { 0x307bec } else { p.line })))
        .active(|s| s.opacity(0.74))
        .child(body)
}

pub fn toggle(value: f32, p: Palette) -> Div {
    let t = value.clamp(0., 1.);
    row()
        .w(px(43.))
        .h(px(25.))
        .rounded_full()
        .bg(rgb(p.track))
        .child(
            div()
                .absolute()
                .inset_0()
                .rounded_full()
                .bg(rgb(0x22b573))
                .opacity(t),
        )
        .child(
            div()
                .absolute()
                .top(px(2.))
                .left(px(2. + 18. * t))
                .rounded_full()
                .w(px(21.))
                .h(px(21.))
                .bg(gpui::white())
                .shadow_sm(),
        )
}

fn line(window: &mut Window, color: u32, thickness: f32, pts: impl Iterator<Item = Point<Pixels>>) {
    let mut builder = PathBuilder::stroke(px(thickness));
    for (i, pt) in pts.enumerate() {
        if i == 0 {
            builder.move_to(pt)
        } else {
            builder.line_to(pt)
        }
    }
    if let Ok(path) = builder.build() {
        window.paint_path(path, rgb(color))
    }
}

pub fn ring(percent: f32, color: u32, track: u32, n: f32) -> impl IntoElement {
    canvas(
        |_, _, _| (),
        move |b, _, window, _| {
            for (f, c) in [(1., track), (percent.clamp(0., 100.) / 100., color)] {
                if f <= 0. {
                    continue;
                }
                let count = (f * 96.).ceil() as usize;
                line(
                    window,
                    c,
                    3.5,
                    (0..=count).map(|i| {
                        let a = TAU * f * i as f32 / count as f32 - FRAC_PI_2;
                        b.center() + point(px((n / 2. - 3.) * a.cos()), px((n / 2. - 3.) * a.sin()))
                    }),
                );
            }
        },
    )
    .size(px(n))
}

pub fn plot(samples: Vec<(f32, f32)>, p: Palette) -> impl IntoElement {
    canvas(
        |_, _, _| (),
        move |b, _, window, _| {
            for i in 0..=3 {
                let y = b.top() + b.size.height * (i as f32 / 3.);
                line(
                    window,
                    p.line,
                    1.,
                    [point(b.left(), y), point(b.right(), y)].into_iter(),
                );
            }
            if samples.is_empty() {
                return;
            }
            let min = samples.iter().map(|v| v.1).fold(f32::MAX, f32::min) - 5.;
            let max = samples.iter().map(|v| v.1).fold(f32::MIN, f32::max) + 5.;
            let end = samples.last().unwrap().0.max(60.);
            let mut first = 0;
            for i in 1..=samples.len() {
                if i == samples.len() || samples[i].0 - samples[i - 1].0 > 5. {
                    let points = samples[first..i].iter().map(|&(t, v)| {
                        point(
                            b.right() - b.size.width * ((end - t) / 60.),
                            b.bottom() - b.size.height * ((v - min) / (max - min)),
                        )
                    });
                    if i - first == 1 {
                        let pt = points.clone().next().unwrap();
                        line(
                            window,
                            p.pink,
                            4.,
                            [pt, pt + point(px(3.), px(0.))].into_iter(),
                        )
                    } else {
                        line(window, p.pink, 2.4, points)
                    }
                    first = i;
                }
            }
        },
    )
    .w_full()
    .h(px(112.))
}

pub fn field(yaw: f32, pitch: f32, roll: f32, p: Palette, channels: usize) -> impl IntoElement {
    canvas(
        |_, _, _| (),
        move |b, _, window, _| {
            let r = (f32::from(b.size.width) * 0.44).min(174.);
            let project = |a: f32, s: f32| {
                b.center() + point(px(a.sin() * s * r), px(-a.cos() * s * r * 0.55))
            };
            let direction = yaw.to_radians();
            // Project the listener's forward cone onto the horizontal speaker plane.
            let mut cone = PathBuilder::fill();
            cone.move_to(b.center());
            for i in -24..=24 {
                cone.line_to(project(direction + (i as f32).to_radians(), 0.96));
            }
            cone.line_to(b.center());
            if let Ok(path) = cone.build() {
                window.paint_path(
                    path,
                    linear_gradient(
                        yaw + 180.,
                        linear_color_stop(Hsla::from(rgb(p.blue)).opacity(0.02), 0.),
                        linear_color_stop(Hsla::from(rgb(p.blue)).opacity(0.26), 1.),
                    ),
                );
            }
            for ring in [0.35, 0.68, 1.0] {
                line(
                    window,
                    p.line,
                    1.6,
                    (0..=120).map(|i| project(TAU * i as f32 / 120., ring)),
                );
            }
            let side = if channels == 7 { 90. } else { 110. };
            for a in [-30_f32, 30., 0., -side, side, -150., 150.]
                .iter()
                .take(channels)
            {
                let pt = project(a.to_radians(), 1.);
                let radius = 9.5 - 1.6 * a.to_radians().cos();
                for (extra, opacity) in [(8., 0.07), (4., 0.16), (0., 1.)] {
                    let d = px((radius + extra) * 2.);
                    window.paint_quad(
                        fill(
                            Bounds::centered_at(pt, size(d, d)),
                            Hsla::from(rgb(p.blue)).opacity(opacity),
                        )
                        .corner_radii(px(radius + extra)),
                    );
                }
                window.paint_quad(
                    fill(
                        Bounds::centered_at(pt, size(px(5.), px(5.))),
                        rgb(p.surface),
                    )
                    .corner_radii(px(2.5)),
                );
            }
            let top = project(direction, 0.55) + point(px(0.), px(pitch.clamp(-45., 45.) * 0.45));
            line(window, p.blue, 3., [b.center(), top].into_iter());
            let r = roll.to_radians();
            let v = point(
                px((r + direction).cos() * 21.),
                px((r + direction).sin() * 14.),
            );
            line(
                window,
                p.text,
                6.,
                [b.center() - v, b.center() + v].into_iter(),
            );
            window.paint_quad(
                fill(
                    Bounds::centered_at(b.center(), size(px(36.), px(34.))),
                    linear_gradient(
                        155.,
                        linear_color_stop(rgb(p.muted), 0.),
                        linear_color_stop(rgb(p.text), 0.85),
                    ),
                )
                .corner_radii(px(18.)),
            );
        },
    )
    .w_full()
    .h(px(220.))
}
