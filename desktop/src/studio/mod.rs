//! Orthographic studio. Mesh coordinates are in model units, +Y up, +Z forward.
mod light;
mod mesh;
use crate::device::{artwork, identity};
use serde_json::Value;
use std::f32::consts::{PI, TAU};

pub use mesh::Renderer;

#[derive(Clone, Copy, Default, Debug, PartialEq)]
struct V(f32, f32, f32);

impl std::ops::Add for V {
    type Output = Self;
    fn add(self, v: Self) -> Self {
        Self(self.0 + v.0, self.1 + v.1, self.2 + v.2)
    }
}
impl std::ops::Sub for V {
    type Output = Self;
    fn sub(self, v: Self) -> Self {
        Self(self.0 - v.0, self.1 - v.1, self.2 - v.2)
    }
}
impl std::ops::Mul<f32> for V {
    type Output = Self;
    fn mul(self, s: f32) -> Self {
        Self(self.0 * s, self.1 * s, self.2 * s)
    }
}
impl V {
    fn dot(self, v: Self) -> f32 {
        self.0 * v.0 + self.1 * v.1 + self.2 * v.2
    }
    fn unit(self) -> Self {
        self * (1. / self.dot(self).max(0.00001).sqrt())
    }
    fn yaw(self, a: f32) -> Self {
        let (s, c) = a.sin_cos();
        Self(c * self.0 - s * self.2, self.1, c * self.2 + s * self.0)
    }
    fn pitch(self, a: f32) -> Self {
        let (s, c) = a.sin_cos();
        Self(self.0, c * self.1 - s * self.2, c * self.2 + s * self.1)
    }
    fn roll(self, a: f32) -> Self {
        let (s, c) = a.sin_cos();
        Self(c * self.0 - s * self.1, c * self.1 + s * self.0, self.2)
    }
}

fn mix(a: f32, b: f32, t: f32) -> f32 {
    a + (b - a) * t
}
fn smooth(a: f32, b: f32, x: f32) -> f32 {
    let t = ((x - a) / (b - a)).clamp(0., 1.);
    t * t * (3. - 2. * t)
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Model {
    pub art: &'static str,
    pub id: &'static str,
    pub smart: bool,
    pub finish: &'static str,
}
impl Model {
    pub fn for_device(d: &Value) -> Self {
        let entry = identity(d);
        let id = entry.and_then(|m| m["id"].as_str()).unwrap_or("");
        let mut model = Self {
            art: artwork(d),
            smart: artwork(d) == "max" && d["smart_case"] == true,
            id,
            finish: "",
        };
        if let Some(s) = d["finish"].as_str() {
            model.finish = model
                .options()
                .iter()
                .copied()
                .find(|&x| x == s)
                .unwrap_or("");
        }
        model
    }
    pub fn options(self) -> &'static [&'static str] {
        match self.id {
            "airpods-1" | "airpods-2" => &["A1602", "A1938"],
            "airpods-3" => &["A2897", "A2566"],
            "pro-1" => &["A2190", "A2190-MagSafe"],
            "max-1" => &["silver", "space-gray", "sky-blue", "pink", "green"],
            "max-1-usbc" | "max-2" => &["midnight", "starlight", "blue", "purple", "orange"],
            _ => &[],
        }
    }
    fn layout(self) -> Layout {
        let (seat, outside, dock, bottom, width) = match self.art {
            "classic" => (9.4, 44., 0.75, 35.8, 20.15),
            "open3" => (14.1, 47., -0.12, 30.2, 27.2),
            "open" => (13., 46., -0.12, 30.1, 25.05),
            "pro" => (16.4, 51., -0.2, 29.1, 30.3),
            _ => (16.95, 51., -0.04, 31.8, 31.1),
        };
        Layout {
            seat,
            outside,
            dock,
            bottom,
            width,
        }
    }
    fn pro(self) -> bool {
        matches!(self.art, "pro" | "pro3")
    }
}

#[derive(Clone, Copy)]
struct Layout {
    seat: f32,
    outside: f32,
    dock: f32,
    bottom: f32,
    width: f32,
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Pose {
    pub lid: f32,
    pub out: [f32; 2],
    pub wear: [f32; 2],
    pub case: f32,
    pub yaw: f32,
    pub pitch: f32,
    pub spin: f32,
}

pub const PERIOD: f64 = 7.2;
impl Pose {
    pub fn rest(lid: Option<f32>, out: [f32; 2], wear: [f32; 2]) -> Self {
        Self {
            lid: lid.unwrap_or(1.),
            out,
            wear,
            case: if lid.is_some() { 1. } else { 0. },
            yaw: 0.,
            pitch: 0.074,
            spin: 0.,
        }
    }

    // Hold the three-quarter view with the crown towards the camera.
    pub fn resting_view(mut self, model: Model) -> Self {
        if model.art == "max" && !model.smart {
            self.yaw = 1.56;
        }
        self
    }

    /// The case slows into a front three-quarter view as the pair lifts.
    /// Each ear turns about its own acoustic centre, then seats before the next orbit.
    pub fn orbit(seconds: f64, max: bool) -> Self {
        let cycles = seconds / PERIOD;
        let t = (cycles - cycles.floor()) as f32;
        let mut pose = Self::rest(Some(1.), [0.; 2], [0.; 2]);
        if max {
            pose.yaw = TAU * t - 0.27 * (TAU * t).sin();
            pose.pitch = 0.07 + 0.115 * (TAU * t).sin();
            return pose;
        }
        let lift = smooth(0.535, 0.665, t) - smooth(0.855, 0.985, t);
        let u = (t / 0.55).min(1.);
        pose.yaw = 0.018 + 0.31 * t + (TAU - 0.31) * (u - (TAU * u).sin() / TAU);
        pose.pitch = 0.074 - 0.50 * smooth(0.10, 0.28, t) + 0.50 * smooth(0.28, 0.48, t);
        pose.spin = TAU * smooth(0.628, 0.891, t);
        pose.out = [lift; 2];
        pose
    }

    pub fn clear_lid(&mut self) {
        for &out in &self.out {
            let clearance = smooth(0., 0.12, out) * (1. - smooth(0.81, 1., out));
            self.lid = self.lid.max(clearance);
        }
    }

    pub fn settle(self, target: Self, t: f32) -> Self {
        if t >= 1. {
            return target;
        }
        let angle = |a: f32, b: f32| b + ((a - b + PI).rem_euclid(TAU) - PI) * (1. - t);
        Self {
            yaw: angle(self.yaw, target.yaw),
            pitch: mix(self.pitch, target.pitch, t),
            spin: angle(self.spin, target.spin),
            case: mix(self.case, target.case, t),
            lid: mix(self.lid, target.lid, t),
            out: std::array::from_fn(|i| mix(self.out[i], target.out[i], t)),
            wear: std::array::from_fn(|i| mix(self.wear[i], target.wear[i], t)),
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Scene {
    pub model: Model,
    pub pose: Pose,
    pub led: Option<bool>,
    pub dark: bool,
    pub width: usize,
}

#[derive(Clone, Copy, PartialEq)]
enum Part {
    Base,
    Lid,
    Ear(usize),
    Max,
}

impl Scene {
    fn frame(self) -> (f32, f32) {
        let p = self.pose;
        if self.model.art == "max" {
            return if self.model.smart {
                (99., 3.9)
            } else {
                (93., 2.6)
            };
        }
        let classic = self.model.art == "classic";
        let spread = p.out[0].max(p.out[1]);
        let zoom = smooth(0., if classic { 0.36 } else { 0.54 }, spread);
        let span = if classic {
            116. + 28. * zoom
        } else {
            111. + 32. * zoom
        };
        let rise = if classic { 6.2 } else { 4.65 };
        let offset = mix(6.8, rise, p.lid) - zoom * (if classic { 5.8 } else { 3.8 });
        (
            mix(if classic { 79. } else { 71. }, span, p.case),
            mix(if classic { 6.8 } else { 2.3 }, offset, p.case),
        )
    }

    fn ear(self, index: usize, v: V) -> V {
        let profile = self.model.layout();
        let p = self.pose;
        let classic = self.model.art == "classic";
        let out = p.out[index];
        let side = if index == 0 { 1. } else { -1. };
        let extend = smooth(0.36, 0.94, out);
        let lift = smooth(0., 0.365, out);
        let settle = smooth(0.62, 1., out);
        let worn = p.wear[index];
        let rise = if classic { 28.8 } else { 22.7 };
        let seat = (if self.model.art == "pro3" { 2.65 } else { 4.4 })
            + rise * (lift - settle)
            + (4.5 + 5. * worn) * settle;
        let free = 1. - p.case;
        let expose = mix(extend, 1., free);
        let distance = mix(
            mix(profile.seat, profile.outside, extend),
            if classic {
                17.
            } else if self.model.pro() {
                18.5
            } else {
                13.8
            },
            free,
        );
        let progress = expose * (0.74 + 0.26 * worn);
        let turn = if classic {
            if index == 0 { 3.99 } else { 3.12 }
        } else if self.model.pro() {
            if self.model.art == "pro3" {
                -0.81
            } else {
                -0.94
            }
        } else {
            -0.69
        };
        let yaw = profile.dock + turn * smooth(0., 0.86, progress);
        let tilt = if classic {
            0.13
        } else if self.model.pro() {
            0.34
        } else {
            0.47
        };
        let point = v
            .yaw(-yaw)
            .pitch(if self.model.art == "pro3" {
                0.29 * progress
            } else {
                -0.16 * progress
            })
            .roll(tilt * progress)
            .yaw(p.spin);
        let scale = 1. + 0.095 * settle + 0.06 * worn * expose;
        V(point.0 * side, point.1, point.2) * scale
            + V(-side * distance, mix(seat, 2. + 3.8 * worn, free), 0.)
    }

    fn place(self, part: Part, point: V) -> V {
        let p = self.pose;
        if part == Part::Max {
            return point
                .yaw(p.yaw - if self.model.smart { 0. } else { 0.69 })
                .pitch(p.pitch - 0.07);
        }
        let v = match part {
            Part::Base => point,
            Part::Lid => {
                let pivot = V(0., 0., -9.55);
                (point - pivot).pitch(-1.81 * p.lid) + pivot
            }
            Part::Ear(i) => self.ear(i, point),
            Part::Max => unreachable!(),
        };
        let center = V(0., -4., -1.5);
        (v - center).yaw(p.yaw).pitch(p.pitch) + center
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;
    #[test]
    fn finish_cannot_cross_generations() {
        let m = |id: &str, finish: &str| Model::for_device(&json!({"model_id":id,"finish":finish}));
        assert_eq!(m("max-2", "silver").finish, "");
        assert_eq!(m("max-1", "green").finish, "green");
        assert_eq!(m("max-1-usbc", "orange").finish, "orange");
        assert_eq!(m("airpods-1", "A1938").finish, "A1938");
        assert_eq!(m("airpods-4", "A1938").finish, "");
        assert_eq!(m("pro-1", "A2190-MagSafe").finish, "A2190-MagSafe");
        assert_eq!(m("airpods-3", "A2566").finish, "A2566");
    }

    #[test]
    fn loop_has_no_hold_or_velocity_break() {
        for max in [true, false] {
            let step = 1. / 60.;
            let p = |t| Pose::orbit(t, max);
            assert_eq!(p(0.), p(PERIOD * 3.));
            let before = p(PERIOD - step);
            let after = p(step);
            let left = p(0.).yaw + TAU - before.yaw;
            let right = after.yaw - p(0.).yaw;
            assert!(left > 0. && (left - right).abs() < 0.00001);
            assert_eq!(before.out, after.out);
            for i in 0..432 {
                let a = p(i as f64 * step);
                let b = p(i as f64 * step + step);
                assert_ne!(a, b);
                assert_eq!(
                    a.settle(Pose::rest(None, [1.; 2], [0.; 2]), 1.),
                    Pose::rest(None, [1.; 2], [0.; 2])
                );
            }
        }
    }
}
