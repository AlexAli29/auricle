//! Exact damped oscillator. Changing a target never resets position or momentum.
use std::{collections::HashMap, time::Instant};

#[derive(Clone, Copy)]
pub struct Curve(pub f32, pub f32, pub f32);
pub const OBJECT: Curve = Curve(1., 220., 26.);
pub const CONTROL: Curve = Curve(1., 640., 46.);
pub const TAB: Curve = Curve(1., 380., 35.);
pub const PRESS: Curve = Curve(1., 1250., 62.);
pub const SLIDE: Curve = Curve(1., 490., 37.);

#[derive(Default)]
struct Spring {
    x: f32,
    v: f32,
}

impl Spring {
    fn step(&mut self, to: f32, dt: f32, Curve(m, k, c): Curve) -> bool {
        let a = c / (2. * m);
        let discriminant = k / m - a * a;
        let omega = discriminant.abs().sqrt();
        let (cos, sin) = if omega < 1e-3 {
            (1., dt)
        } else if discriminant > 0. {
            ((omega * dt).cos(), (omega * dt).sin() / omega)
        } else {
            ((omega * dt).cosh(), (omega * dt).sinh() / omega)
        };
        let decay = (-a * dt).exp();
        let y = self.x - to;
        self.x = to + decay * (y * cos + (self.v + a * y) * sin);
        self.v = decay * (self.v * cos - (a * self.v + k / m * y) * sin);
        if (self.x - to).abs() < 0.001 && self.v.abs() < 0.01 {
            self.x = to;
            self.v = 0.;
            false
        } else {
            true
        }
    }
}

#[derive(Default)]
pub struct Motion {
    springs: HashMap<String, Spring>,
    last: Option<Instant>,
    dt: f32,
    reduced: bool,
    pub active: bool,
    pub hover: Option<String>,
    pub pressed: Option<String>,
    pub preview: Option<(&'static str, usize)>,
}
impl Motion {
    pub fn reset_product(&mut self) {
        for k in [
            "bud-l",
            "bud-r",
            "wear-l",
            "wear-r",
            "case-visible",
            "lid",
            "left",
            "right",
            "case",
        ] {
            self.springs.remove(k);
        }
    }
    pub fn begin(&mut self, reduced: bool) {
        let now = Instant::now();
        self.dt = self
            .last
            .replace(now)
            .map_or(0., |t| now.duration_since(t).as_secs_f32())
            .min(0.04);
        // An input after rest has only just happened. No part of the idle
        // interval belongs to the new transition.
        if !self.active {
            self.dt = 0.;
        }
        self.active = false;
        self.reduced = reduced;
    }
    pub fn value(&mut self, key: &str, target: f32, curve: Curve) -> f32 {
        self.from(key, target, target, curve)
    }
    pub fn from(&mut self, key: &str, start: f32, target: f32, curve: Curve) -> f32 {
        let s = self
            .springs
            .entry(key.into())
            .or_insert(Spring { x: start, v: 0. });
        if self.reduced {
            *s = Spring { x: target, v: 0. }
        } else {
            self.active |= s.step(target, self.dt, curve)
        }
        s.x
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn interruption_keeps_momentum() {
        let mut s = Spring::default();
        s.step(1., 0.09, OBJECT);
        let x = s.x;
        s.step(0., 0.001, OBJECT);
        assert!(s.x > x && s.v > 0.);
        for _ in 0..150 {
            s.step(0., 0.01, OBJECT);
        }
        assert_eq!(s.x, 0.);
    }
    #[test]
    fn switches_start_at_rest_and_reduced_motion_cancels_in_flight() {
        let mut motion = Motion::default();
        motion.begin(false);
        assert_eq!(motion.value("switch", 0., SLIDE), 0.);
        motion.last = Some(Instant::now() - std::time::Duration::from_secs(2));
        motion.begin(false);
        assert_eq!(motion.value("switch", 1., SLIDE), 0.);
        assert!(motion.active);
        motion.dt = 1. / 60.;
        let mid = motion.value("switch", 1., SLIDE);
        assert!(mid > 0. && mid < 1.);
        motion.begin(true);
        assert_eq!(motion.value("switch", 1., SLIDE), 1.);
        assert!(!motion.active);
        motion.begin(false);
        assert_eq!(motion.value("switch", 1., SLIDE), 1.);
        assert!(!motion.active);
    }

    #[test]
    fn refresh_independent() {
        for hz in [60, 90, 120, 144, 165, 240] {
            let mut s = Spring::default();
            for _ in 0..hz {
                s.step(1., 0.25 / hz as f32, TAB);
            }
            let mut once = Spring::default();
            once.step(1., 0.25, TAB);
            assert!((s.x - once.x).abs() < 1e-4);
        }
    }
}
