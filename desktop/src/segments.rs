//! Shared selection and pointer feedback for icon bars and wrapping text controls.
use super::{Shell, design::*};
use auricle_desktop::motion::{Motion, PRESS, SLIDE};
use gpui::{prelude::*, *};
use std::{cell::Cell, rc::Rc};

// GPUI SVG paint needs an explicit tint, even inside a colored text run.
#[derive(IntoElement)]
pub struct SegmentIcon(pub &'static str, pub f32);

impl RenderOnce for SegmentIcon {
    fn render(self, win: &mut Window, _: &mut App) -> impl IntoElement {
        svg()
            .path(format!("icons/{}.svg", self.0))
            .size(px(self.1))
            .text_color(win.text_style().color)
    }
}

fn feedback(
    motion: &mut Motion,
    key: String,
    el: Stateful<Div>,
    cx: &Context<Shell>,
) -> (Stateful<Div>, f32, f32) {
    let hover = motion.value(
        &format!("hover:{key}"),
        (motion.hover.as_ref() == Some(&key)) as u8 as f32,
        PRESS,
    );
    let press = motion.value(
        &format!("press:{key}"),
        (motion.pressed.as_ref() == Some(&key)) as u8 as f32,
        PRESS,
    );
    let down = key.clone();
    let el = el
        .cursor_pointer()
        .on_hover(cx.listener(move |s, inside: &bool, _, cx| {
            if *inside {
                s.motion.hover = Some(key.clone());
            } else if s.motion.hover.as_ref() == Some(&key) {
                s.motion.hover = None;
            }
            cx.notify();
        }))
        .on_mouse_down(
            MouseButton::Left,
            cx.listener(move |s, _, _, cx| {
                s.motion.pressed = Some(down.clone());
                cx.notify();
            }),
        );
    (el, hover, press)
}

pub fn switch_control(
    motion: &mut Motion,
    key: &str,
    on: bool,
    enabled: bool,
    p: Palette,
    cx: &Context<Shell>,
) -> Stateful<Div> {
    let id = format!("switch:{key}");
    let control = row()
        .id(SharedString::from(id.clone()))
        .flex_none()
        .w(px(48.))
        .h(px(30.))
        .justify_center();
    let (control, hover, press) = if enabled {
        feedback(motion, id.clone(), control, cx)
    } else {
        (control.opacity(0.55), 0., 0.)
    };
    let t = motion.value(&id, on as u8 as f32, SLIDE).clamp(0., 1.);
    let travel = 4. * t * (1. - t);
    let lift = 0.5 * hover + 4.5 * press + 1.4 * travel;
    let width = 26. + 4. * travel;
    let tint = if p.dark { 0x32d76f } else { 0x2dbd57 };
    let track = if p.dark { 0x50535f } else { 0xc2cad5 };
    let fill = rgb(track).blend(Rgba { a: t, ..rgb(tint) });
    control.child(
        div()
            .relative()
            .w(px(46.))
            .h(px(28.))
            .rounded_full()
            .bg(fill)
            .child(
                div()
                    .absolute()
                    .inset_0()
                    .rounded_full()
                    .when(!p.solid, |e| {
                        e.bg(linear_gradient(
                            180.,
                            linear_color_stop(rgba(0x13213820), 0.),
                            linear_color_stop(rgba(0xffffff18), 1.),
                        ))
                        .border_1()
                        .border_color(rgba(0x16203812))
                    }),
            )
            .child(
                div()
                    .absolute()
                    .top(px(3. - lift))
                    .left(px(3. + (40. - width) * t - lift))
                    .w(px(width + lift * 2.))
                    .h(px(22. + lift * 2.))
                    .rounded_full()
                    .bg(white())
                    .when(!p.solid, |e| {
                        e.bg(linear_gradient(
                            180.,
                            linear_color_stop(white().opacity(1. - press * 0.32), 0.),
                            linear_color_stop(
                                Hsla::from(rgb(0xf1f6ff)).opacity(0.98 - press * 0.72),
                                1.,
                            ),
                        ))
                        .border_1()
                        .border_color(white().opacity(1. - 0.28 * press))
                        .shadow(vec![shadow(1.5, 4. + lift, 0x0813274d)])
                    }),
            ),
    )
}

pub struct Drag {
    group: &'static str,
    source: usize,
    down: MouseDownEvent,
}

type Activate = Rc<dyn Fn(&ClickEvent, &mut Window, &mut App)>;

struct Segment {
    active: bool,
    content: Stateful<Div>,
    activate: Activate,
}

pub struct Segments {
    key: &'static str,
    items: Vec<Segment>,
}

impl Segments {
    pub fn new(key: &'static str) -> Self {
        Self { key, items: vec![] }
    }

    pub fn push(
        &mut self,
        content: Div,
        active: bool,
        click: impl Fn(&ClickEvent, &mut Window, &mut App) + 'static,
    ) {
        let id = (self.key, self.items.len());
        self.items.push(Segment {
            active,
            content: content.id(id),
            activate: Rc::new(click),
        });
    }

    pub fn choice(
        &mut self,
        title: impl Into<SharedString>,
        active: bool,
        click: impl Fn(&ClickEvent, &mut Window, &mut App) + 'static,
    ) {
        self.push(
            row()
                .justify_center()
                .min_h(px(31.))
                .px(px(11.))
                .text_size(px(13.))
                .font_weight(FontWeight::MEDIUM)
                .child(title.into()),
            active,
            click,
        )
    }

    pub fn action(
        &mut self,
        title: impl Into<SharedString>,
        active: bool,
        method: &'static str,
        params: serde_json::Value,
        cx: &Context<Shell>,
    ) {
        self.choice(
            title,
            active,
            cx.listener(move |s, _, _, cx| s.invoke(method, params.clone(), cx)),
        )
    }

    pub fn render(self, motion: &mut Motion, p: Palette, cx: &Context<Shell>) -> Div {
        row().child(self.track(row().flex_wrap().gap(px(2.)).p(px(3.)), motion, p, cx))
    }

    pub fn bar(
        self,
        width: f32,
        height: f32,
        motion: &mut Motion,
        p: Palette,
        cx: &Context<Shell>,
    ) -> Div {
        self.track(
            row().w(px(width)).h(px(height)).flex_none().p(px(5.)),
            motion,
            p,
            cx,
        )
    }

    fn track(self, layout: Div, motion: &mut Motion, p: Palette, cx: &Context<Shell>) -> Div {
        if self.items.is_empty() {
            return div();
        }
        let mut children = Vec::with_capacity(self.items.len());
        let mut weights = Vec::with_capacity(self.items.len());
        let mut lift = 0_f32;
        let group = self.key;
        // Only local navigation follows the pointer. A device write can be
        // rejected, so its marker always follows the last reported state.
        let drag = motion
            .preview
            .filter(|(name, _)| *name == group && matches!(group, "tab" | "profiles"))
            .map(|(_, idx)| idx);
        let grab = motion.value(&format!("grab:{group}"), drag.is_some() as u8 as f32, PRESS);
        for (index, item) in self.items.into_iter().enumerate() {
            let active = drag.map_or(item.active, |i| i == index);
            let click = item.activate.clone();
            let view = cx.entity();
            let el = item
                .content
                .on_mouse_down(
                    MouseButton::Left,
                    cx.listener(move |s, event: &MouseDownEvent, _, cx| {
                        s.drag = Some(Drag {
                            group,
                            source: index,
                            down: event.clone(),
                        });
                        s.motion.preview = Some((group, index));
                        cx.notify();
                    }),
                )
                .on_mouse_move(cx.listener(move |s, _, _, cx| {
                    if let Some(d) = s.drag.as_ref()
                        && d.group == group
                        && s.motion.preview != Some((group, index))
                    {
                        s.motion.preview = Some((group, index));
                        cx.notify();
                    }
                }))
                .on_mouse_up(MouseButton::Left, move |up, win, cx| {
                    // GPUI dispatches an ordinary click only inside the original
                    // slot. Complete cross-slot drags once, on release in this group.
                    let down = view
                        .read(cx)
                        .drag
                        .as_ref()
                        .filter(|d| d.group == group && d.source != index)
                        .map(|d| d.down.clone());
                    if let Some(down) = down {
                        (item.activate)(
                            &ClickEvent::Mouse(MouseClickEvent {
                                down,
                                up: up.clone(),
                            }),
                            win,
                            cx,
                        );
                    }
                })
                .on_click(move |e, w, cx| click(e, w, cx));
            let key = format!("{}:{index}", self.key);
            let t = motion
                .value(&format!("select:{key}"), active as u8 as f32, SLIDE)
                .clamp(0., 1.);
            let (el, h, down) = feedback(motion, key, el, cx);
            lift = lift.max((0.33 * h + grab) * t);
            let color = rgb(p.muted).blend(Rgba {
                a: t,
                ..rgb(p.blue)
            });
            let highlight = if p.dark { white() } else { rgb(p.blue).into() };
            children.push(el.flex_none().rounded_full().text_color(color).bg(
                highlight.opacity((0.063 * h * (1. - grab) + 0.04 * down * t) * (1. - 0.75 * t)),
            ));
            weights.push(t);
        }
        // Measure once in prepaint. The first child paints underneath the
        // labels using this frame's actual, possibly wrapped, slot bounds.
        let bounds = Rc::new(Cell::new(Vec::new()));
        let slots = bounds.clone();
        layout
            .relative()
            .on_children_prepainted(move |children, _, _| bounds.set(children))
            .child(
                canvas(
                    |_, _, _| (),
                    move |b, _, win, cx| {
                        let children = slots.take();
                        let [_, first, ..] = &children[..] else {
                            return;
                        };
                        let items = &children[1..];
                        let wrapped = items.iter().any(|item| item.top() != first.top());
                        paint_glass(
                            self.key,
                            cx,
                            win,
                            b,
                            p,
                            if wrapped {
                                18.
                            } else {
                                f32::from(b.size.height) * 0.5
                            },
                            None,
                        );
                        if let Some((rect, travel)) = marker(items, &weights) {
                            let rect = rect.dilate(px(1.6 * lift));
                            paint_glass(
                                self.key,
                                cx,
                                win,
                                rect,
                                p,
                                f32::from(rect.size.height) * 0.5,
                                Some(lift + travel),
                            );
                        }
                    },
                )
                .absolute()
                .inset_0(),
            )
            .children(children)
    }
}

// Normalized spring weights keep the marker inside the track if modes disappear,
// and preserve its position and momentum when a new target interrupts a move.
fn marker(items: &[Bounds<Pixels>], weights: &[f32]) -> Option<(Bounds<Pixels>, f32)> {
    let sum: f32 = weights.iter().sum();
    if sum < 0.001 {
        return None;
    }
    let mut rect = Bounds::<Pixels>::default();
    let mut travel = 1.;
    for (item, weight) in items.iter().zip(weights) {
        let t = *weight / sum;
        rect.origin += item.origin * t;
        rect.size.width += item.size.width * t;
        rect.size.height += item.size.height * t;
        travel -= t * t;
    }
    let stretch = rect.size.width * (0.09 * travel);
    rect.origin.x -= stretch;
    rect.size.width += stretch * 2.;
    Some((rect, travel))
}

fn shadow(y: f32, blur: f32, color: u32) -> BoxShadow {
    BoxShadow {
        color: rgba(color).into(),
        offset: point(px(0.), px(y)),
        blur_radius: px(blur),
        spread_radius: px(0.),
    }
}

fn paint_glass(
    key: &'static str,
    cx: &mut App,
    win: &mut Window,
    b: Bounds<Pixels>,
    p: Palette,
    radius: f32,
    lift: Option<f32>,
) {
    let raised = lift.is_some();
    let r = px(radius).min(b.size.width * 0.5);
    if p.solid {
        win.paint_quad(fill(b, rgb(if raised { p.surface } else { p.track })).corner_radii(r));
        return;
    }
    let energy = lift.unwrap_or_default();
    let shade = match (p.dark, raised) {
        (true, false) => 0x03081730,
        (true, true) => 0x03081760,
        (false, false) => 0x1a36681a,
        (false, true) => 0x1a366839,
    };
    win.paint_shadows(
        b,
        r.into(),
        &[shadow(2. + energy, if raised { 7. } else { 14. }, shade)],
    );
    crate::glass::lens(key, b, p, f32::from(r), raised, win, cx);
    // A directional glint runs along each rim and fades over the bend.
    // Keep the glints local so moving the pointer cannot flash an entire bar.
    let alpha = if p.dark { 0.42 } else { 0.82 };
    for bottom in [false, true] {
        let sign = if bottom { -1. } else { 1. };
        let light = if bottom { p.light } else { 1. - p.light };
        let strength = alpha * (0.45 + 0.9 * light + 0.62 * energy);
        let w = b.size.width * 0.5;
        let h = b.size.height * 0.5;
        let curve = r - px(0.6);
        let corner = b.center() + point((r - w) * sign, (r - h) * sign);
        let mut edge = PathBuilder::stroke(px(1.15));
        for i in 0..=12 {
            let a = i as f32 * std::f32::consts::FRAC_PI_2 / 12.;
            let pt = corner - point(curve * a.sin() * sign, curve * a.cos() * sign);
            if i == 0 {
                edge.move_to(pt);
            } else {
                edge.line_to(pt);
            }
        }
        if let Ok(path) = edge.build() {
            win.paint_path(
                path,
                linear_gradient(
                    if bottom { 0. } else { 180. },
                    linear_color_stop(white().opacity(strength), 0.),
                    linear_color_stop(white().opacity(0.), 1.),
                ),
            );
        }
        let start = corner - point(px(0.), curve * sign);
        let extent = (w - r) * 2.;
        if extent > px(1.) {
            let mut line = PathBuilder::stroke(px(1.15));
            line.move_to(start);
            line.line_to(start + point(extent * sign, px(0.)));
            if let Ok(path) = line.build() {
                win.paint_path(
                    path,
                    linear_gradient(
                        if bottom { 270. } else { 90. },
                        linear_color_stop(white().opacity(strength), 0.),
                        linear_color_stop(white().opacity(0.), 0.45 + 0.5 * light),
                    ),
                );
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::marker;
    use gpui::{Bounds, point, px, size};

    #[test]
    fn marker_uses_current_layout_for_wrapping_and_fractional_scroll() {
        let a = Bounds::new(point(px(120.), px(-18.5)), size(px(64.), px(31.)));
        let b = Bounds::new(point(px(4.), px(14.5)), size(px(110.), px(31.)));
        assert!(marker(&[a, b], &[0., 0.]).is_none());
        assert_eq!(marker(&[a, b], &[1., 0.]), Some((a, 0.)));
        assert_eq!(marker(&[a, b], &[0., 1.]), Some((b, 0.)));
        let (mid, travel) = marker(&[a, b], &[0.5, 0.5]).unwrap();
        assert_eq!(mid.center(), (a.center() + b.center()) * 0.5);
        assert!(travel > 0. && mid.size.width > px(87.));
        // A filtered mode can disappear while its spring is still moving.
        assert_eq!(marker(&[b], &[0.4]), Some((b, 0.)));
    }
}
