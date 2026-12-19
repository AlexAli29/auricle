//! Small CPU rasterizer. Positions and normals are transformed once per vertex.
//! A shared depth buffer handles the lid, wells, stems and both sides of the orbit.
use super::*;
use image::RgbaImage;

#[derive(Clone, Copy)]
struct Vertex {
    p: V,
    n: V,
    ao: f32,
    mat: u8,
}

struct Mesh {
    points: Vec<Vertex>,
    triangles: Vec<[usize; 3]>,
}

fn take<const N: usize>(data: &mut &[u8]) -> Option<[u8; N]> {
    let (bytes, rest) = data.split_first_chunk::<N>()?;
    *data = rest;
    Some(*bytes)
}

impl Mesh {
    fn read(data: &mut &[u8]) -> Option<Self> {
        let count = u32::from_le_bytes(take(data)?) as usize;
        let faces = u32::from_le_bytes(take(data)?) as usize;
        if !(3..65536).contains(&count) || !(1..130000).contains(&faces) {
            return None;
        }
        let mut points = Vec::with_capacity(count);
        for _ in 0..count {
            let mut vec = |scale: f32| -> Option<V> {
                let mut f = || Some(i16::from_le_bytes(take(data)?) as f32 / scale);
                Some(V(f()?, f()?, f()?))
            };
            let p = vec(512.)?;
            let n = vec(32767.)?;
            let [ao, mat] = take(data)?;
            points.push(Vertex {
                p,
                n,
                ao: ao as f32 / 255.,
                mat,
            });
        }
        let mut triangles = Vec::with_capacity(faces);
        for _ in 0..faces {
            let mut tri = [0; 3];
            for id in &mut tri {
                *id = u16::from_le_bytes(take(data)?) as usize;
                if *id >= count {
                    return None;
                }
            }
            triangles.push(tri);
        }
        Some(Self { points, triangles })
    }
}

struct Assembly {
    art: &'static str,
    body: Mesh,
    pair: Option<(Mesh, Mesh)>,
}
impl Assembly {
    fn read(art: &'static str, mut data: &[u8]) -> Option<Self> {
        if &take::<4>(&mut data)? != b"AUR1" {
            return None;
        }
        let body = Mesh::read(&mut data)?;
        let pair = if matches!(art, "max" | "smart") {
            None
        } else {
            Some((Mesh::read(&mut data)?, Mesh::read(&mut data)?))
        };
        data.is_empty().then_some(Self { art, body, pair })
    }
}

fn asset(art: &str) -> &'static [u8] {
    match art {
        "pro3" => include_bytes!("../../meshes/pro3.mesh"),
        "open" => include_bytes!("../../meshes/open.mesh"),
        "open3" => include_bytes!("../../meshes/open3.mesh"),
        "classic" => include_bytes!("../../meshes/classic.mesh"),
        "pro" => include_bytes!("../../meshes/pro.mesh"),
        "smart" => include_bytes!("../../meshes/smart.mesh"),
        "max" => include_bytes!("../../meshes/max.mesh"),
        _ => &[],
    }
}

#[derive(Clone, Copy, Default)]
struct Sample {
    depth: f32,
    color: [u8; 4],
}

#[derive(Default)]
struct Canvas {
    buf: Vec<Sample>,
    shell: Vec<Sample>,
    projected: Vec<(V, V)>,
    w: usize,
    start: usize,
    end: usize,
    h: usize,
    unit: f32,
    origin: f32,
    diagonal: bool,
}

impl Canvas {
    fn shell_camera(&self, mut scene: Scene) -> (f32, f32) {
        // Only the earphones move into close-up. Hold the case and its shadow
        // in the wider framing until the last translucent sample is gone.
        scene.pose.case = 1.;
        let (span, offset) = scene.frame();
        let unit = self.w as f32 / span;
        (unit, self.h as f32 * 0.5 - offset * unit)
    }

    fn draw_pair(&mut self, scene: Scene, body: &Mesh, lid: &Mesh, ear: &Mesh) {
        let alpha = scene.pose.case;
        let fading = alpha > 0. && alpha < 1.;
        if alpha > 0. {
            self.draw(scene, Part::Lid, lid);
            self.draw(scene, Part::Base, body);
        }
        if fading {
            // Resolve the frontmost surface of each layer separately. A nearly
            // transparent wall must not write opaque depth over the stems.
            std::mem::swap(&mut self.buf, &mut self.shell);
            self.buf.resize(self.shell.len(), Sample::default());
            self.buf.fill(Sample::default());
        }
        for i in 0..2 {
            self.draw(scene, Part::Ear(i), ear);
        }
        if fading {
            for (ear, shell) in self.buf.iter_mut().zip(&self.shell) {
                if shell.depth <= ear.depth {
                    continue;
                }
                if ear.depth == 0. {
                    *ear = *shell;
                    continue;
                }
                // The underlying earpiece is opaque. Keep straight alpha for GPUI.
                let a = shell.color[3] as u32;
                for c in 0..3 {
                    let blended = a * shell.color[c] as u32 + (255 - a) * ear.color[c] as u32;
                    ear.color[c] = ((blended + 127) / 255) as u8;
                }
            }
        }
    }

    fn draw(&mut self, scene: Scene, part: Part, mesh: &Mesh) {
        let (unit, screen_y) = if matches!(part, Part::Base | Part::Lid) {
            self.shell_camera(scene)
        } else {
            (self.unit, self.origin)
        };
        let origin = scene.place(part, V::default());
        let axis = |v| scene.place(part, v) - origin;
        let x = axis(V(1., 0., 0.));
        let y = axis(V(0., 1., 0.));
        let z = axis(V(0., 0., 1.));
        let rotate = |p: V| x * p.0 + y * p.1 + z * p.2;
        self.projected.clear();
        self.projected.extend(mesh.points.iter().map(|v| {
            let p = rotate(v.p) + origin;
            (
                V(
                    self.w as f32 * 0.5 + p.0 * unit - 0.5,
                    screen_y - p.1 * unit - 0.5,
                    p.2 + 100.,
                ),
                rotate(v.n),
            )
        }));
        for &[ia, ib, ic] in &mesh.triangles {
            let (a, na) = self.projected[ia];
            let (b, nb) = self.projected[ib];
            let (c, nc) = self.projected[ic];
            if a.1.min(b.1).min(c.1) >= self.end as f32 || a.1.max(b.1).max(c.1) < self.start as f32
            {
                continue;
            }
            let e = b - a;
            let f = c - a;
            let area = e.0 * f.1 - f.0 * e.1;
            if area.abs() < 1e-6 || na.2.max(nb.2).max(nc.2) < -0.05 {
                continue;
            }
            let min_x = a.0.min(b.0).min(c.0).ceil() as usize;
            let max_x = (a.0.max(b.0).max(c.0) as usize + 1).min(self.w);
            let min_y = (a.1.min(b.1).min(c.1).ceil() as usize).max(self.start);
            let max_y = (a.1.max(b.1).max(c.1) as usize + 1).min(self.end);
            let v = mesh.points[ia];
            let w = mesh.points[ib];
            let u = mesh.points[ic];
            let du = 1. / area;
            for row in min_y..max_y {
                let dy = row as f32 - a.1;
                // Keep two diagonal subpixels at intermediate DPI, four in
                // the smaller HUD. Both grids stay fixed throughout the turn.
                let step = 1 + usize::from(self.diagonal);
                let first = min_x + ((min_x ^ row) & (step - 1));
                for col in (first..max_x).step_by(step) {
                    let dx = col as f32 - a.0;
                    let l = (dx * f.1 - f.0 * dy) * du;
                    let m = (e.0 * dy - dx * e.1) * du;
                    if l.min(m).min(1. - l - m) < -0.00004 {
                        continue;
                    }
                    let pixel = &mut self.buf[(row - self.start) * self.w + col];
                    let depth = a.2 + e.2 * l + f.2 * m;
                    if depth <= pixel.depth {
                        continue;
                    }
                    let n = (na + (nb - na) * l + (nc - na) * m).unit();
                    let p = v.p + (w.p - v.p) * l + (u.p - v.p) * m;
                    let ao = v.ao + (w.ao - v.ao) * l + (u.ao - v.ao) * m;
                    let mat = if l.max(m) < 1. - l - m {
                        v.mat
                    } else if l > m {
                        w.mat
                    } else {
                        u.mat
                    };
                    pixel.color = scene.shade(part, p, n, ao, mat);
                    pixel.depth = depth;
                }
            }
        }
    }

    fn resolve(&self, scene: Scene, data: &mut [u8]) {
        let size = scene.width;
        let height = size * 3 / 5;

        let samples = self.w / size;
        let taps = if self.diagonal { 2 } else { samples * samples };
        let max = scene.model.art == "max";
        let case = if max { 1. } else { scene.pose.case };
        let shadow_y = if max {
            0.945 * height as f32
        } else {
            let (unit, origin) = self.shell_camera(scene);
            mix(
                0.845 * height as f32,
                (origin + scene.model.layout().bottom * unit) / samples as f32,
                case,
            )
        };
        let alpha = if scene.dark { 105. } else { 57. };
        for (i, rgba) in data.as_chunks_mut::<4>().0.iter_mut().enumerate() {
            let (x, y) = (i % size, i / size);
            let dy = ((y + self.start / samples) as f32 - shadow_y) / size as f32;
            let mut sum = [0u32; 4];
            for j in 0..samples {
                let first = (y * samples + j) * self.w + x * samples;
                for pixel in &self.buf[first..first + samples] {
                    let a = pixel.color[3] as u32;
                    sum[3] += a;
                    for (v, &c) in sum[..3].iter_mut().zip(&pixel.color) {
                        *v += c as u32 * a;
                    }
                }
            }
            let total = sum[3];
            if let Some(coverage) = std::num::NonZeroU32::new(total) {
                for c in 0..3 {
                    rgba[c] = ((sum[c] + total / 2) / coverage) as u8;
                }
                rgba[3] = (total / taps as u32) as u8;
            } else if dy.abs() < 0.09 {
                let dx = x as f32 / size as f32 - 0.5;
                let shadow = |x: f32| (-x * x * 22. - dy * dy * 1240.).exp();
                let mut strength = shadow(dx) * case;
                if !max {
                    for (idx, side) in [-1., 1.].iter().enumerate() {
                        strength += 0.45
                            * shadow((dx - side * mix(0.21, 0.375, case)) * 2.2)
                            * mix(1., smooth(0.6, 1., scene.pose.out[idx]), case);
                    }
                }
                let floor = (height - y - self.start / samples - 1) as f32 / size as f32;
                strength *= smooth(0., 0.04, floor);
                rgba.copy_from_slice(&[14, 21, 37, (alpha * strength) as u8]);
            }
        }
    }
}

/// A worker owns exactly one product and reuses its depth and vertex buffers.
#[derive(Default)]
pub struct Renderer {
    assembly: Option<Assembly>,
    bands: [Canvas; 4],
}

impl Renderer {
    pub fn render(&mut self, scene: Scene) -> Option<RgbaImage> {
        if !(10..=2400).contains(&scene.width) {
            return None;
        }
        let art = if scene.model.smart {
            "smart"
        } else {
            scene.model.art
        };
        if !self.assembly.as_ref().is_some_and(|a| a.art == art) {
            self.assembly = Assembly::read(art, asset(art));
        }
        let assembly = self.assembly.as_ref()?;
        let samples = if scene.width > 540 { 1 } else { 2 };
        let height = scene.width * 3 / 5;
        let mut image = RgbaImage::new(scene.width as u32, height as u32);
        let rows = height.div_ceil(self.bands.len());
        std::thread::scope(|scope| {
            for (i, (c, rgba)) in self
                .bands
                .iter_mut()
                .zip(image.as_mut().chunks_mut(rows * scene.width * 4))
                .enumerate()
            {
                scope.spawn(move || {
                    c.start = i * rows * samples;
                    c.end = ((i + 1) * rows).min(height) * samples;
                    c.w = samples * scene.width;
                    c.h = samples * (scene.width * 3 / 5);
                    c.diagonal = samples == 2 && scene.width > 345;
                    let (span, offset) = scene.frame();
                    c.unit = c.w as f32 / span;
                    c.origin = c.h as f32 * 0.5 - offset * c.unit;
                    c.buf.resize(c.w * (c.end - c.start), Sample::default());
                    c.buf.fill(Sample::default());
                    if let Some((lid, ear)) = &assembly.pair {
                        c.draw_pair(scene, &assembly.body, lid, ear);
                    } else {
                        c.draw(scene, Part::Max, &assembly.body);
                    }
                    c.resolve(scene, rgba);
                });
            }
        });
        Some(image)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::device::catalog;
    use serde_json::json;

    #[test]
    fn truncated_and_invalid_meshes_fail_closed() {
        let data = asset("pro3");
        for end in [0, 4, 11, 23, data.len() - 1] {
            assert!(Assembly::read("pro3", &data[..end]).is_none());
        }
        let mut corrupt = data.to_vec();
        let end = corrupt.len();
        corrupt[end - 2..].fill(255);
        assert!(Assembly::read("pro3", &corrupt).is_none());
        assert!(Assembly::read("bad", asset("bad")).is_none());
    }

    #[test]
    fn a_fading_shell_never_cuts_off_the_stems() {
        let mut renderer = Renderer::default();
        for id in ["airpods-2", "airpods-3", "airpods-4", "pro-2", "pro-3"] {
            let model = Model::for_device(&json!({"model_id":id}));
            let mut scene = Scene {
                model,
                pose: Pose::rest(None, [0.; 2], [0.; 2]),
                led: None,
                width: 260,
                dark: true,
            };
            let pair = renderer.render(scene).unwrap();
            for alpha in [0.002, 0.04, 0.28, 0.5, 1., 0.5, 0.28, 0.04, 0.002] {
                scene.pose.case = alpha;
                let image = renderer.render(scene).unwrap();
                for mut row in [
                    image.rows().next().unwrap(),
                    image.rows().next_back().unwrap(),
                ] {
                    assert!(row.all(|p| p[3] == 0), "{id} cut at {alpha}");
                }
                if alpha < 0.01 {
                    let missing = pair
                        .pixels()
                        .zip(image.pixels())
                        .filter(|(a, b)| a[3] == 255 && b[3] < 128)
                        .count();
                    assert!(missing < 20, "{id} lost {missing} opaque pixels");
                }
            }
        }
    }

    #[test]
    fn rear_reflections_keep_detail_and_shadows_fade_before_the_edge() {
        let mut renderer = Renderer::default();
        for width in [260, 410, 560] {
            let model = Model::for_device(&json!({"model_id":"pro-3"}));
            let scene = Scene {
                model,
                pose: Pose::orbit(126. / 60., false),
                led: None,
                width,
                dark: true,
            };
            let image = renderer.render(scene).unwrap();
            let peak = image
                .pixels()
                .filter(|p| p[3] == 255)
                .map(|p| p[1])
                .max()
                .unwrap();
            assert!((245..255).contains(&peak));
            assert!(image.rows().next_back().unwrap().all(|p| p[3] == 0));
        }
    }

    #[test]
    fn every_profile_builds_a_transparent_complete_frame() {
        let mut renderer = Renderer::default();
        for entry in catalog() {
            let model = Model::for_device(&json!({"model_id":entry["id"]}));
            let pose = Pose::orbit(0., model.art == "max");
            let scene = Scene {
                model,
                pose,
                led: None,
                width: 130,
                dark: false,
            };
            let image = renderer.render(scene).expect("embedded geometry");
            assert!(
                image.pixels().filter(|p| p[3] == 255).count() > 970,
                "{}",
                model.id
            );
            assert!(image.pixels().any(|p| p[3] > 0 && p[3] < 255));
            assert!(
                image
                    .enumerate_pixels()
                    .all(|(x, y, p)| x > 0 && y > 0 && x < 129 && y < 77 || p[3] < 160)
            );
        }
    }

    #[test]
    fn crest_and_contacts_clear_the_frame_and_case_during_extraction() {
        for art in ["classic", "pro", "pro3", "open", "open3"] {
            let assembly = Assembly::read(art, asset(art)).unwrap();
            let (_, ear) = assembly.pair.unwrap();
            let model = Model {
                art,
                id: "",
                smart: false,
                finish: "",
            };
            let layout = model.layout();
            for step in 0..=100 {
                let out = step as f32 / 100.;
                for wear in [0., 0.5, 1.] {
                    let scene = Scene {
                        model,
                        pose: Pose::rest(Some(1.), [out; 2], [wear; 2]),
                        dark: false,
                        width: 410,
                        led: None,
                    };
                    let (span, offset) = scene.frame();
                    for i in 0..2 {
                        let origin = scene.ear(i, V::default());
                        let x = scene.ear(i, V(1., 0., 0.)) - origin;
                        let y = scene.ear(i, V(0., 1., 0.)) - origin;
                        let z = scene.ear(i, V(0., 0., 1.)) - origin;
                        for v in &ear.points {
                            let p = origin + x * v.p.0 + y * v.p.1 + z * v.p.2;
                            if origin.0.abs() > layout.seat + 1. && p.0.abs() < layout.width + 0.2 {
                                assert!(p.1 > 0., "{art} crosses lip at {out} {p:?}");
                            }
                            let height =
                                (p - V(0., -4., -1.5)).pitch(scene.pose.pitch).1 - 4. + offset;
                            assert!(
                                height.abs() < span * 0.30 && p.0.abs() < span * 0.5,
                                "{art} cropped at {out} {p:?}"
                            );
                        }
                    }
                }
            }
        }
    }
}
