//! Analytic light rig and material masks, evaluated on the visible surface.
//! Light directions are fixed in the studio. All cut-outs are in local coordinates.
use super::*;

fn capsule(x: f32, y: f32, half: f32) -> f32 {
    ((x.abs() - half).max(0.).powi(2) + y * y).sqrt()
}

fn white(level: f32) -> V {
    let blue = 0.023 * smooth(1.06, 0.48, level);
    V(level - 0.51 * blue, level - 0.13 * blue, level + blue)
}

// Compress the brightest channel after all light sources, bounce and dye.
// Applying this before the bounce clipped the entire rear panel at grazing angles.
fn shoulder(color: V) -> V {
    let peak = color.0.max(color.1).max(color.2);
    let excess = peak - 0.93;
    if excess <= 0. {
        return color;
    }
    color * ((0.93 + excess / (1. + 14.8 * excess)) / peak)
}

struct Light {
    n: V,
    r: V,
    key: f32,
    spec: f32,
    ao: f32,
    edge: f32,
}
impl Light {
    fn new(n: V, ao: f32) -> Self {
        let r = n * (2. * n.2) - V(0., 0., 1.);
        let window = smooth(-0.32, 0.3, r.2);
        let strip = smooth(0.31, 0.05, (r.0 + 0.58).abs()) * smooth(-0.93, -0.33, r.1);
        let fill = smooth(0.23, 0.038, (r.0 - 0.82).abs()) * smooth(-0.58, 0.15, r.1);
        let rim = smooth(0.24, 0.025, (r.2 + 0.38).abs()) * smooth(0.18, 0.73, r.0.abs());
        let ceiling = smooth(0.54, 0.77, r.1) * smooth(-0.7, 0.1, r.2);
        let spec = (strip + 0.88 * fill) * window + 0.58 * ceiling + 0.96 * rim;
        let key = n.dot(V(-0.42, 0.69, 0.59));
        Self {
            n,
            r,
            key,
            spec,
            ao,
            edge: (1. - n.2.max(0.)).powi(2),
        }
    }
    fn polymer(&self, case: bool) -> f32 {
        let r = self.r;
        let flag = smooth(0.29, 0.015, (r.0 - 0.49).abs()) * smooth(-0.05, 0.6, r.2);
        let bounce = smooth(-0.65, -0.91, r.1) * smooth(-0.3, 0.8, r.2);
        let base = if case {
            0.849 + 0.105 * self.key + 0.032 * self.n.1
        } else {
            0.845 + 0.122 * self.key + 0.040 * self.n.1
        };
        let value = base + (0.14 + 0.115 * self.edge) * self.spec - 0.035 * flag + 0.063 * bounce;
        value * (0.57 + 0.43 * self.ao) * (1. - 0.105 * self.edge)
    }
    fn metal(&self) -> f32 {
        0.44 + 0.25 * self.n.2 + 0.30 * self.spec + 0.19 * (self.r.0 * 6.).sin() - 0.18 * self.edge
    }
    fn vent(&self, x: f32, y: f32) -> f32 {
        0.105 + 0.045 * self.spec + 0.058 * (x * 17.).sin() * (y * 17.).sin() * self.n.2
    }
}

impl Scene {
    fn shell(self, part: Part, V(x, y, z): V, l: &Light) -> V {
        let m = self.model;
        let layout = m.layout();
        let mut value = l.polymer(true);
        value += 0.009 * smooth(-31., -4., y) * smooth(0.3, 0.92, l.n.2);
        value -= 0.013 * smooth(-8., -26., y) * smooth(0.3, 0.92, l.n.2);
        let base = part == Part::Base;
        let hinge = layout.width * 0.46;
        if z < -8.2 && x.abs() < hinge && y.abs() < if base { 2.8 } else { 1.9 } {
            let seam = (x.abs() - hinge * 0.63).abs();
            return white(
                (0.46 + 0.29 * l.n.2 + 0.105 * l.spec - 0.14 * (y * 2.3).sin())
                    * smooth(0., 0.18, seam).max(0.45),
            );
        }
        if !base {
            let inner = smooth(3.2, 0.15, y) * smooth(0., -0.42, l.n.1);
            value = mix(value, 0.97, 0.48 * inner);
            if y > 0.6 && l.n.1 < 0. && z.abs() < 9.4 {
                value = mix(value, 0.85 - 0.05 * l.n.1, 0.5 * smooth(0.6, 3., y));
            }

            let rim = capsule(x, z, layout.width - 10.6);
            value -= 0.056 * smooth(0.48, 0.02, (rim - 9.05).abs()) * smooth(0.85, 0.14, y);
            return white(value);
        }

        let usb = matches!(
            m.id,
            "pro-2-usbc"
                | "pro-3"
                | "airpods-4"
                | "airpods-4-anc"
                | "airpods-5"
                | "airpods-5-wireless"
        );
        let looped = matches!(m.id, "pro-2" | "pro-2-usbc" | "pro-3");
        if y < -layout.bottom + 2. && !m.id.is_empty() {
            let hole = capsule(x, z, if usb { 2.93 } else { 2.68 });
            let size = if usb { 1.69 } else { 1.03 };
            if hole < size + 0.27 {
                return white(if hole > size {
                    0.55 * l.metal()
                } else if usb && capsule(x, z, 2.42) < 0.34 {
                    0.32 + 0.12 * l.key
                } else {
                    0.059 + 0.018 * z
                });
            }
            if looped || matches!(m.id, "airpods-4-anc" | "airpods-5-wireless") {
                let at = if looped { 13.6 } else { 10.6 };
                let dx = (x - at).abs();
                if capsule((dx - 2.18).abs(), z, 0.) < 0.66
                    || capsule(dx, z, 0.) < 0.66
                    || looped && capsule(x + at, z, 0.) < 0.61
                {
                    return white(l.vent(x, z));
                }
            }
        }
        if looped && x > layout.width - 2.5 {
            let ring = capsule(y + 9.2, z, 2.);
            if ring < 1.68 {
                return white(if ring > 1.47 {
                    0.41
                } else if capsule((y + 9.2).abs() - 1.98, z, 0.) < 1.04 {
                    0.11 + 0.06 * l.spec
                } else {
                    l.metal()
                });
            }
        }
        if z < -8.5 && matches!(m.art, "classic" | "open3" | "pro") && !m.id.is_empty() {
            let button = (x * x + (y + 11.3).powi(2)).sqrt();
            value -= 0.22 * smooth(0.22, 0.05, (button - 3.95).abs());
        }
        let classic = m.art == "classic";
        let front = if classic { m.finish == "A1938" } else { true };
        let led = if front && z > 8. {
            (x * x + (y + if classic { 7.3 } else { 6.25 }).powi(2)).sqrt()
        } else if classic && m.finish == "A1602" && y > -0.8 {
            (x * x + z * z).sqrt()
        } else {
            100.
        };
        if led < 1.48 {
            if let Some(charged) = self.led {
                let tint = if charged {
                    V(0.2, 0.965, 0.55)
                } else {
                    V(1., 0.615, 0.143)
                };
                let strength = smooth(0.84, 0.43, led) + 0.16 * smooth(1.48, 0.7, led);
                return white(value) * (1. - strength) + tint * strength;
            }
            if !matches!(m.art, "pro3" | "open") {
                value *= 1. - 0.73 * smooth(0.73, 0.48, led);
            }
        }
        value *= 1. - 0.075 * smooth(-1.3, -0.05, y);
        white(value)
    }

    fn ear_material(self, i: usize, p: V, l: &Light) -> f32 {
        let m = self.model;
        let classic = m.art == "classic";
        let q = p.roll(if classic {
            -0.1
        } else if m.art == "pro3" {
            0.16
        } else {
            0.46
        });
        let b = if classic {
            p + V(3.84, 0., 4.68)
        } else {
            p + V(5.43, 0., -0.35)
        };
        let b = b.yaw(if m.pro() { 1.04 } else { 0.69 });
        let vent = |x, y| l.vent(x, y);
        let glass = 0.029 + 0.082 * smooth(-0.45, 0.75, l.r.1) + 0.063 * l.spec;
        let mut level = l.polymer(false);
        if classic {
            if b.1 < -27.58 {
                return if b.1 < -28.87 && capsule(b.0, b.2, 0.) < 0.88 {
                    vent(b.0, b.2)
                } else {
                    l.metal()
                };
            }
            if q.0 > 5. && capsule(q.1 - 0.84, q.2, 1.23) < 1.53 {
                return vent(q.1, q.2);
            }
            if capsule((q.0 - 6.07) * 3.12, q.1 - 0.23, 0.) < 0.81 && q.2.abs() > 2.4
                || p.2 > 1.8 && capsule(p.0 + 6.17, p.1 + 0.54, 0.) < 0.71
            {
                return glass;
            }
            if p.2 > 4.7 && capsule(p.0 - 3.03, p.1 + 0.61, 0.33) < 0.68
                || p.0 < -2.
                    && p.2 > 0.
                    && capsule(p.1 - 4.44, p.2 - 3.89 + 1.55 * (p.1 - 4.44), 0.58) < 0.48
            {
                return vent(p.0, p.1);
            }
        } else if m.pro() {
            let pro3 = m.art == "pro3";
            let x = q.0 + if pro3 { 0. } else { 0.56 };
            if x > 8.87 {
                let r = capsule(q.1, q.2 * 0.93, 0.);
                if x < 12.87 && r < 2.56 {
                    return vent(q.1, q.2) + 0.073;
                }
                let diffuse = (0.842 + 0.125 * l.key + 0.037 * l.n.1) * (0.36 + 0.64 * l.ao);
                return diffuse * (0.7 + 0.3 * smooth(2.43, 4.8, r));
            }
            let sy = p.1 - 3.6;
            let slot = capsule(sy, p.0 + 8.86 - 0.20 * sy, 1.43);
            let face = (p.yaw(0.55) - V(0., if pro3 { 5.24 } else { 314. / 100. }, 0.)).roll(0.38);
            let sensor = if pro3 {
                capsule((face.0 - 0.63) * 0.74, face.1 * 1.31, 0.)
            } else if m.id == "pro-1" {
                capsule(face.0, face.1, 1.65)
            } else {
                capsule(face.1 + 2.3, face.0 - 0.7, 1.55) * 1.25
            };
            if p.2 > 0. && sensor < 1.47 {
                return glass;
            }
            if p.2 > 0. && slot < 1.06 && p.0 < -9.2 && p.2 < 1.
                || p.0 < -6. && capsule(p.1 - 0.72, p.2 + 3.9, 2.34) < 1.21
            {
                return vent(p.1, p.2);
            }
            if pro3 && q.2 < -4. && capsule(q.0 - 4.2, q.1 + 0.8, 0.9) < 1.43 {
                return glass;
            }
            if b.1 < -19.8 && b.2.abs() > 1.1 && capsule(b.0, b.1 + 21.10, 1.23) < 0.87 {
                return if capsule(b.0, b.1 + 21.09, 0.66) < 0.34 {
                    0.06
                } else {
                    l.metal()
                };
            }
        } else {
            let third = m.art == "open3";
            if q.0 > 5. && capsule(q.1 * if third { 0.584 } else { 0.545 }, q.2, 0.) < 2.20 {
                return vent(q.1, q.2);
            }
            if third {
                let x = (q.0 - 1.78) * 0.915;
                let y = (q.1 - 3.1) * 1.05 + x * 0.065;
                if p.2 > 6. && capsule(x, y, 1.55) < 1.96 {
                    return if capsule(x + 1.6, y, 0.) < 1.74 {
                        vent(x, y)
                    } else {
                        glass
                    };
                }
                if b.1 < -21.45 {
                    return l.metal();
                }
            } else {
                if p.2 > 4. && capsule((q.0 - 5.46) * 1.20, q.1 - 2.25, 0.55) < 1.19 {
                    return glass;
                }
                if p.1 > 4. && capsule(p.2 - 4.31, (p.0 + 0.93 * p.2 - 3.36) * 0.75, 1.84) < 1.04 {
                    return vent(p.0, p.2);
                }
                if capsule((b.0.abs() - 2.26) * 1.29, b.1 + 20.83, 0.) < 0.94 {
                    return l.metal();
                }
            }
            if p.0 < -6. && capsule(p.1 - 1.2, p.2 + 1.7, 1.3) < 1.1 {
                return vent(p.1, p.2);
            }
        }
        if (q.0 - 4.5).abs() < 0.044 && p.1 > -7. {
            level *= 0.93;
        }
        let y = b.1 + if classic { 23.67 } else { 17.7 };
        if y.abs() < 0.96 && b.0.abs() < 0.67 && b.2 > 2. {
            let x = if i == 0 { b.0 } else { -b.0 };
            let mark = if i == 0 {
                y < -0.72
            } else {
                ((capsule(x, y - 0.42, 0.) - 0.46).abs() < 0.12 && x > 0.)
                    || (y.abs() < 0.11 || y > 0.78) && x < 0.14
                    || y < 0. && (x + 0.59 * y).abs() < 0.13
            };
            if mark || (x + 0.52).abs() < 0.12 {
                level *= 0.57;
            }
        }
        let seated = self.pose.case * (1. - smooth(0., 0.17, self.pose.out[i]));
        let fill = 0.91 + 0.057 * l.n.1 - 0.095 * smooth(0., -5., p.1);
        mix(level, fill, 0.42 * seated) * (1. - 0.14 * seated * smooth(0., -6., p.1))
    }

    pub(super) fn shade(self, part: Part, p: V, n: V, ao: f32, mat: u8) -> [u8; 4] {
        let l = Light::new(n, ao);
        let color = match part {
            Part::Base | Part::Lid => self.shell(part, p, &l),
            Part::Ear(i) => white(self.ear_material(i, p, &l)),
            Part::Max => self.headset(p, &l, mat),
        };
        let alpha = match part {
            Part::Base | Part::Lid => self.pose.case,
            _ => 1.,
        };
        let color = shoulder(color);
        [color.0, color.1, color.2, alpha].map(|x| (255. * x + 0.5) as u8)
    }

    fn headset(self, p: V, l: &Light, material: u8) -> V {
        // Shell and textile have different dyes, even on the light finishes.
        let (shell, fabric) = match self.model.finish {
            "silver" => (0xdde1e5, 0xefeeef),
            "space-gray" => (0x69696e, 0x3a393d),
            "sky-blue" => (0x91acbd, 0x577281),
            "green" => (0xbed1c1, 0xd3e0ce),
            "pink" => (0xef9c93, 0xcd5957),
            "midnight" => (0x414956, 0x353b45),
            "starlight" => (0xe7dac8, 0xe0d4c2),
            "blue" => (0xadc4d0, 0x798e9a),
            "orange" => (0xf4b69d, 0xffb388),
            "purple" => (0xc9c3db, 0xd6cfe1),
            _ => (0xe4e8ef, 0xeeeef1),
        };
        let tint = |rgb: u32| {
            V(
                (rgb >> 16) as f32,
                ((rgb >> 8) & 255) as f32,
                (rgb & 255) as f32,
            ) * (1. / 255.)
        };
        let q = V(p.0.abs() - 20.02, p.1 + 2.76, p.2).roll(0.495) + V(2.55, 12.48, 0.);
        let v = l.n;
        if material == 9 {
            let x = p.0.abs();
            let seam = 1. - 0.4 * smooth(1., 0., x) * smooth(-12.8, -14.3, p.1);
            let edge = capsule(x, (p.1 + 8.6).min(0.), 8.45) - 4.7;
            let binding = 1. - 0.32 * smooth(0.31, 0., (edge + 0.45).abs()) * smooth(6.54, 7., p.2);
            let light = 0.80 + 0.19 * l.key + 0.13 * l.n.1 + 0.13 * smooth(-20., -2., p.1);
            return tint(fabric) * (light * l.ao * binding * seam)
                + V(1., 1., 1.) * (0.025 * l.spec);
        }
        if material == 3 {
            return white(l.metal());
        }
        if material == 5 || material == 8 {
            return white(0.08 + 0.15 * l.spec);
        }
        if material == 1 || material == 2 || material == 6 || material == 4 {
            let (s, t) = if material == 2 {
                ((p.1 + 1.4).atan2(p.0) * 20.08, p.2)
            } else {
                (q.1, q.2)
            };
            // Attenuate frequencies above the pixel footprint on the knit.
            let energy = smooth(190., 960., self.width as f32) * smooth(0.25, 0.87, v.2);
            let weave = (s * 18. + t * 6.).sin() * (t * 20. - s * 5.).sin() * energy * 0.66;
            let light = match material {
                4 => 0.89 + 0.14 * l.key,
                6 => 0.5 - 0.037 * q.1 + 0.1 * weave,
                2 => 0.85 + 0.1 * l.key + 0.19 * weave,
                _ => 0.87 + 0.21 * l.key + 0.12 * l.edge + 0.16 * weave,
            };
            return tint(fabric) * (light * (0.35 + 0.65 * l.ao))
                + V(1., 1., 1.) * (0.044 * l.spec);
        }
        if q.1 < -8.
            && p.0 > 0.
            && !self.model.id.is_empty()
            && capsule(q.2, q.0 - 2.2, 0.82) < if self.model.id == "max-1" { 0.27 } else { 0.42 }
        {
            return white(0.11 + 0.14 * l.spec);
        }
        let strip = smooth(0.51, 0., (v.0 + 0.51).abs()) * smooth(-0.74, 0.16, v.1);
        let level = 0.61
            + 0.28 * v.dot(V(0.87, 0.68, 0.46))
            + 0.11 * v.1
            + 0.36 * strip
            + 0.35 * smooth(-0.45, -1., v.0)
            + 0.16 * l.edge;
        let gloss = 0.06 * l.spec + 0.08 * smooth(-0.5, 0.45, v.1);
        tint(shell) * (level * l.ao) + V(gloss, gloss, gloss)
    }
}
