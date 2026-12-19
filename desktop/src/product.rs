//! The frame clock belongs to the window. A slow frame never queues a movie.
use super::*;
use auricle_desktop::{
    device::{Position, batteries, placement},
    motion::Curve,
    studio::{Model, Pose, Renderer, Scene},
};
use image::Frame;
use std::sync::Arc;

#[derive(Default)]
struct Turn {
    start: Option<Instant>,
    offset: f64,
    paused: bool,
}

impl Turn {
    fn seconds(&self, now: Instant) -> f64 {
        self.offset
            + self
                .start
                .filter(|_| !self.paused)
                .map_or(0., |t| now.duration_since(t).as_secs_f64())
    }
    fn observe(&mut self, waiting: bool, now: Instant) {
        if waiting != self.start.is_some() {
            *self = Self {
                start: waiting.then_some(now),
                ..Self::default()
            };
        }
    }
}

struct Output {
    generation: u64,
    image: Option<Arc<RenderImage>>,
}

#[derive(Clone, Copy)]
struct Handoff {
    at: Instant,
    from: Pose,
    before: Pose,
    step: f32,
}

impl Handoff {
    const SECONDS: f32 = 0.5;

    fn sample(self, target: Pose, t: f32) -> Pose {
        // Cubic Hermite interpolation preserves the incoming velocity, including
        // across the 2π seam. Ignore a stale or simultaneous observation.
        let mut p = self.from.settle(target, t * t * (3. - 2. * t));
        if (0.001..0.09).contains(&self.step) {
            use std::f32::consts::{PI, TAU};
            let gain = Self::SECONDS * t * (1. - t).powi(2) / self.step;
            let rate = |a: f32, b: f32| ((a - b + PI).rem_euclid(TAU) - PI) * gain;
            let a = self.from;
            let b = self.before;
            p.yaw += rate(a.yaw, b.yaw);
            p.pitch += rate(a.pitch, b.pitch);
            p.spin += rate(a.spin, b.spin);
            let advance = |v: f32, x: f32, y: f32| (v + (x - y) * gain).clamp(0., 1.);
            p.case = advance(p.case, a.case, b.case);
            p.lid = advance(p.lid, a.lid, b.lid);
            for i in 0..2 {
                p.out[i] = advance(p.out[i], a.out[i], b.out[i]);
                p.wear[i] = advance(p.wear[i], a.wear[i], b.wear[i]);
            }
        }
        p
    }
}

pub struct Player {
    requests: Sender<(u64, Scene)>,
    generation: u64,
    frames: async_channel::Receiver<Output>,
    submitted: Option<Scene>,
    current: Option<Output>,
    pending: usize,
    active: bool,
    scale: f32,
    key: (String, &'static str),
    turn: Turn,
    previous: Option<Handoff>,
    transition: Option<Handoff>,
    shown: usize,
    initialized: bool,
    intervals: Vec<f32>,
    last: Option<Instant>,
}

impl Player {
    pub fn new() -> Self {
        let (requests, queue) = async_channel::bounded(1);
        let (tx, frames) = async_channel::bounded(1);
        thread::spawn(move || {
            let mut renderer = Renderer::default();
            while let Ok((generation, scene)) = queue.recv_blocking() {
                let image = renderer.render(scene).map(|mut rgba| {
                    for pixel in rgba.pixels_mut() {
                        pixel.0.swap(0, 2);
                    }
                    Arc::new(RenderImage::new([Frame::new(rgba)]))
                });
                if tx.send_blocking(Output { generation, image }).is_err() {
                    break;
                }
            }
        });
        Self {
            requests,
            generation: 0,
            frames,
            submitted: None,
            current: None,
            pending: 0,
            active: false,
            scale: 1.,
            key: Default::default(),
            turn: Turn::default(),
            previous: None,
            transition: None,
            shown: 0,
            initialized: false,
            intervals: vec![],
            last: None,
        }
    }

    pub fn starting(&self) -> bool {
        self.active && !self.initialized && self.current.is_none() && self.pending != 0
    }
    fn clear(&mut self, win: &mut Window) {
        if let Some(image) = self.current.take().and_then(|o| o.image)
            && let Err(e) = win.drop_image(image)
        {
            eprintln!("Releasing product texture: {e}");
        }
    }

    pub fn begin(&mut self, win: &mut Window) {
        self.scale = win.scale_factor();
        self.active = false;
        while let Ok(frame) = self.frames.try_recv() {
            self.pending -= 1;
            if frame.generation != self.generation {
                continue;
            }
            self.clear(win);
            self.current = Some(frame);
            self.initialized = true;
        }
    }

    pub fn finish(&mut self, win: &mut Window, bench: bool, launched: Instant) {
        if !self.active {
            self.clear(win);
            self.submitted = None;
            self.last = None;
        } else if bench
            && let Some(out) = &self.current
            && let Some(image) = &out.image
            && image.id.0 != self.shown
        {
            let now = Instant::now();
            if self.shown == 0 {
                eprintln!(
                    "first_product_ms={:.2}",
                    launched.elapsed().as_secs_f64() * 1000.
                );
            }
            self.shown = image.id.0;
            if let Some(prev) = self.last.replace(now)
                && self.intervals.len() < 50000
            {
                self.intervals
                    .push(now.duration_since(prev).as_secs_f32() * 1000.);
            }
        }
    }

    pub fn metrics(&mut self) {
        let v = &mut self.intervals;
        if !v.is_empty() {
            v.sort_by(f32::total_cmp);
            let at = |p: usize| v[v.len() * p / 100];
            eprintln!(
                "product_ms n={} p50={:.2} p95={:.2} p99={:.2} over25={}",
                v.len(),
                at(50),
                at(95),
                at(99),
                v.iter().filter(|&&x| x > 25.).count()
            );
        }
    }

    fn present(
        &mut self,
        scene: Scene,
        w: f32,
        p: design::Palette,
        motion: &mut Motion,
    ) -> AnyElement {
        self.active = true;
        // Leave the newest pose in the one-slot queue while the worker draws.
        // Waiting for the previous result here would cost an entire refresh
        // whenever the renderer misses the compositor deadline by a fraction.
        if self.submitted != Some(scene) {
            match self.requests.force_send((self.generation, scene)) {
                Ok(replaced) => self.pending += usize::from(replaced.is_none()),
                Err(_) => {
                    self.pending = 0;
                    return design::icon("pods", w * 0.28, p.muted).into_any_element();
                }
            }
            self.submitted = Some(scene);
        }
        motion.active |= self.pending != 0;
        let stage = div()
            .relative()
            .flex_none()
            .w(px(w))
            .h(px(w * 0.6))
            .flex()
            .items_center()
            .justify_center();
        let Some(out) = self
            .current
            .as_ref()
            .filter(|o| o.generation == self.generation)
        else {
            return stage.into_any_element();
        };

        match &out.image {
            Some(image) => stage.child(img(image.clone()).size_full()),
            None => stage.child(design::icon("pods", w * 0.28, p.muted)),
        }
        .into_any_element()
    }
}

pub fn waiting(d: &Value) -> bool {
    d["connected"] != true && (d["connecting"] == true || d["link"] == "reconnecting")
}

impl Shell {
    pub fn hero(&mut self, p: design::Palette, d: &Value, w: f32) -> AnyElement {
        let model = Model::for_device(d);
        let address = d["address"].as_str().unwrap_or("");
        let stage = &mut self.product;
        if address != stage.key.0 || model.id != stage.key.1 {
            stage.generation = stage.generation.wrapping_add(1);
            stage.submitted = None;
            stage.key = (address.into(), model.id);
            stage.turn = Turn::default();
            stage.previous = None;
            stage.transition = None;
            self.motion.reset_product();
        }
        let now = Instant::now();
        let reduced = self.prefs["reduce"] == true;
        let moving = waiting(d);
        let was_turning = stage.turn.start.is_some();
        stage.turn.observe(moving, now);
        if was_turning != moving {
            stage.transition = stage.previous.map(|last| Handoff { at: now, ..last });
        }
        let position = placement(d);
        let lid = match d["lid"].as_str() {
            Some("open") => Some(1.),
            Some("closed") => Some(0.),
            _ => None,
        }
        .filter(|_| !position.contains(&Position::Unknown) && d["connected"] == true);
        let mut coordinate = |key: &str, x: f32| {
            self.motion
                .value(key, x, Curve(1., 148., 24.))
                .clamp(0., 1.)
        };
        let mut out = [0.; 2];
        let mut wear = [0.; 2];
        for i in 0..2 {
            out[i] = coordinate(
                ["bud-l", "bud-r"][i],
                f32::from(position[i] != Position::Case),
            );
            wear[i] = coordinate(
                ["wear-l", "wear-r"][i],
                f32::from(position[i] == Position::Worn),
            );
        }
        let mut pose = Pose::rest(lid, out, wear).resting_view(model);
        pose.lid = coordinate("lid", lid.unwrap_or(1.));
        pose.case = coordinate("case-visible", f32::from(lid.is_some()));
        let case = batteries(d, d["connected"] == true)[2];
        let led = case
            .level
            .filter(|_| case.live && lid == Some(1.) && !moving)
            .map(|v| v == 100);
        if moving {
            let elapsed = if reduced { 0. } else { stage.turn.seconds(now) };
            pose = Pose::orbit(elapsed, model.art == "max");
            self.motion.active |= !stage.turn.paused && !reduced;
        }
        if let Some(handoff) = stage.transition {
            let t = now.duration_since(handoff.at).as_secs_f32() / Handoff::SECONDS;
            if t >= 1. || reduced {
                stage.transition = None;
            } else {
                pose = handoff.sample(pose, t);
                self.motion.active = true;
            }
        }
        // Never let the lid sweep through a moving stem, including on a
        // rapid close/reopen or an interrupted connection.
        pose.clear_lid();
        stage.previous = Some(Handoff {
            at: now,
            from: pose,
            before: stage.previous.map_or(pose, |h| h.from),
            step: stage
                .previous
                .map_or(0., |h| now.duration_since(h.at).as_secs_f32()),
        });
        let scene = Scene {
            model,
            pose,
            led,
            dark: p.dark,
            width: (w * stage.scale).round().clamp(100., 960.) as usize,
        };
        stage.present(scene, w, p, &mut self.motion)
    }
}

#[cfg(feature = "simulator")]
impl Shell {
    pub fn studio_key(&mut self, key: &str, cx: &mut Context<Self>) -> bool {
        let now = Instant::now();
        let t = &mut self.product.turn;
        let d = &self.state["devices"][0];
        let m = Model::for_device(d);
        match key {
            "space" | "left" | "right" if t.start.is_some() => {
                let delta = match key {
                    "left" => -1. / 60.,
                    "right" => 1. / 60.,
                    _ => 0.,
                };
                t.offset = t.seconds(now) + delta;
                t.start = Some(now);
                t.paused = key != "space" || !t.paused;
            }
            "up" | "down" | "r" | "p" | "enter" | "c" | "e" => {
                let list = auricle_desktop::device::catalog();
                let index = list
                    .iter()
                    .position(|x| x["id"] == m.id)
                    .unwrap_or_default();
                let next = match key {
                    "up" => (index + list.len() - 1) % list.len(),
                    "down" => (index + 1) % list.len(),
                    _ => index,
                };
                let id = list[next]["id"].as_str().unwrap();
                let mut state = self.state.clone();
                simulator::select_model(&mut state, id);
                if next == index {
                    state["devices"][0]["finish"] = json!(m.finish);
                }
                self.notice.clear();
                match key {
                    "enter" => {}
                    "c" | "e" => {
                        simulator::change(
                            &mut state,
                            &mut self.settings,
                            "disconnect_device",
                            &json!({}),
                        );
                        state["devices"][0]["battery"] = Value::Null;
                        state["devices"][0]["lid"] = Value::Null;
                        if key == "e" {
                            self.notice = self
                                .tr("Connection failed", "Не удалось подключиться")
                                .into();
                        }
                    }
                    _ => {
                        simulator::waiting(&mut state);
                        self.product.turn = Turn::default();
                        self.notice.clear();
                    }
                }
                self.event(Event::Frame(json!({"event":"state","data":state})), cx);
            }
            "m" => {
                self.prefs["reduce"] = json!(self.prefs["reduce"] != true);
            }
            "s" if m.art == "max" => {
                self.state["devices"][0]["smart_case"] = json!(!m.smart);
            }
            "f" => {
                let opts = m.options();
                let finish = opts
                    .iter()
                    .position(|s| *s == m.finish)
                    .map_or(0, |i| i + 1);
                self.state["devices"][0]["finish"] = json!(opts.get(finish));
            }
            _ => return false,
        }
        cx.notify();
        true
    }
    pub fn studio_controls(&self, d: &Value, p: design::Palette, cx: &Context<Self>) -> Div {
        use design::*;
        let m = Model::for_device(d);
        let mut strip = row().gap(px(16.)).justify_center();
        for (key, title) in [
            ("up", "‹"),
            (
                "space",
                if self.product.turn.paused {
                    self.tr("Play", "Пуск")
                } else {
                    self.tr("Pause", "Пауза")
                },
            ),
            ("down", "›"),
        ] {
            strip = strip.child(
                button(key, title, p, key == "space")
                    .min_h(px(42.))
                    .px(px(20.))
                    .on_click(cx.listener(move |s, _, _, cx| {
                        s.studio_key(key, cx);
                    })),
            );
        }
        let elapsed = self.product.turn.seconds(Instant::now());
        let fraction = if self.prefs["reduce"] == true {
            0.
        } else {
            elapsed.rem_euclid(auricle_desktop::studio::PERIOD) / auricle_desktop::studio::PERIOD
        };
        let timeline = div()
            .w(px(252.))
            .h(px(3.))
            .rounded_full()
            .bg(rgb(p.track))
            .child(
                div()
                    .h_full()
                    .rounded_full()
                    .bg(rgb(p.blue))
                    .w(px(252. * fraction as f32)),
            );
        let mut controls = col()
            .gap(px(16.))
            .items_center()
            .child(timeline)
            .child(strip);
        if !m.options().is_empty() {
            let title = if m.finish.is_empty() {
                self.tr("Case or finish", "Кейс или цвет")
            } else {
                m.finish
            };
            controls = controls.child(button("finish", title, p, false).on_click(cx.listener(
                |s, _, _, cx| {
                    s.studio_key("f", cx);
                },
            )));
        }
        if m.art == "max" {
            controls = controls.child(button("smart", "S   Smart Case", p, m.smart).on_click(
                cx.listener(|s, _, _, cx| {
                    s.studio_key("s", cx);
                }),
            ));
        }
        controls
            .child(p.description(self.tr(
                "↑ ↓  Model     ← →  Frame     R  Restart",
                "↑ ↓  Модель     ← →  Кадр     R  Сначала",
            )))
            .child(p.description(self.tr(
                "Enter  Connect     C  Cancel     E  Error",
                "Enter  Подключить     C  Отмена     E  Ошибка",
            )))
            .child(p.description(self.tr(
                "F  Finish     M  Reduce motion     Ctrl+7  Events",
                "F  Вариант     M  Меньше движения     Ctrl+7  События",
            )))
    }
}

#[cfg(test)]
mod tests {
    use super::{Duration, Handoff, Instant, Pose, Turn, json, waiting};
    #[test]
    fn interruption_preserves_velocity_and_settles_at_the_live_pose() {
        use std::f32::consts::{PI, TAU};
        let angle = |d: f32| (d + PI).rem_euclid(TAU) - PI;
        let target = Pose::rest(None, [1.; 2], [0.; 2]);
        for i in 0..432 {
            let from = Pose::orbit(i as f64 / 60., false);
            let before = Pose::orbit((i as f64 - 1.) / 60., false);
            let handoff = Handoff {
                at: Instant::now(),
                from,
                before,
                step: 1. / 60.,
            };
            let next = handoff.sample(target, 0.001);
            let speed = angle(next.yaw - from.yaw) / (0.001 * Handoff::SECONDS);
            assert!((speed - angle(from.yaw - before.yaw) * 60.).abs() < 0.04);
            assert_eq!(handoff.sample(target, 1.), target);
        }
    }
    #[test]
    fn repeated_packets_cannot_restart_the_orbit() {
        let mut t = Turn::default();
        let start = Instant::now();
        for second in 0..30 {
            let now = start + Duration::from_secs(second);
            t.observe(true, now);
            assert_eq!(t.seconds(now), second as f64);
        }
        t.observe(false, start + Duration::from_secs(31));
        assert!(t.start.is_none());
        assert!(!waiting(
            &json!({"lid":"open","connected":true,"connecting":true})
        ));
    }
}
