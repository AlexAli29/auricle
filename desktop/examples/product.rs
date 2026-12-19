//! Export the same camera, meshes, materials and motion without opening a window.
use anyhow::{Context, Result, ensure};
use auricle_desktop::{
    device::model,
    studio::{Model, PERIOD, Pose, Renderer, Scene},
};
use serde_json::json;
use std::{env, path::PathBuf, time::Instant};

fn main() -> Result<()> {
    let args: Vec<String> = env::args().skip(1).collect();
    ensure!(
        (4..=6).contains(&args.len()),
        "expected DIRECTORY MODEL WIDTH COUNT [FINISH] [smart]"
    );
    let out = PathBuf::from(&args[0]);
    std::fs::create_dir_all(&out)?;
    let id = &args[1];
    let width = args[2].parse()?;
    let stills = args[3] == "stills";
    let count = if stills { 4 } else { args[3].parse::<usize>()? };
    ensure!(model(id).is_some(), "unknown model {id}");
    let model = Model::for_device(
        &json!({"model_id":id,"finish":args.get(4),"smart_case":args.get(5).is_some_and(|x|x=="smart")}),
    );
    ensure!(
        args.get(4).is_none_or(|s| s == model.finish),
        "invalid finish for {id}"
    );
    let mut renderer = Renderer::default();
    let mut times = vec![];
    let mut previous = None;
    for i in 0..count.max(1) {
        let mut pose = Pose::orbit(PERIOD * i as f64 / count.max(1) as f64, model.art == "max");
        if count == 0 {
            pose = Pose::rest(None, [1.; 2], [1.; 2]).resting_view(model);
        }
        if stills {
            pose = Pose::rest(
                Some(if i == 1 { 0. } else { 1. }),
                [f32::from(i == 3), f32::from(i == 2)],
                [0.; 2],
            );
        }
        let scene = Scene {
            model,
            pose,
            width,
            dark: true,
            led: None,
        };
        let start = Instant::now();
        let image = renderer
            .render(scene)
            .context("invalid mesh or resolution")?;
        times.push(start.elapsed().as_micros());
        let mut edges = [width, width, 0, 0];
        for (x, y, p) in image.enumerate_pixels() {
            if p[3] > 160 {
                let x = x as usize;
                let y = y as usize;
                edges[0] = edges[0].min(x);
                edges[1] = edges[1].min(y);
                edges[2] = edges[2].max(x);
                edges[3] = edges[3].max(y);
            }
        }
        let [l, t, r, b] = edges;
        ensure!(
            r > l && b > t && l > 0 && t > 0 && r + 1 < width && b + 1 < width * 3 / 5,
            "{id} empty or cropped at {i}: {edges:?}"
        );
        if let Some(last) = &previous {
            ensure!(last != &image, "{id} duplicate at {i}");
        }
        if stills {
            let side = ["open", "closed", "left", "right"][i];
            let mut image = image.clone();
            if i > 1 {
                // Isolate the case at the transparent column between it and
                // the already lifted bud, preserving the actual left/right view.
                let side = if i == 2 { 1 } else { -1 };
                let middle = width / 2;
                let split = (1..middle)
                    .map(|dx| (middle as isize + side * dx as isize) as usize)
                    .find(|&x| (0..image.height()).all(|y| image.get_pixel(x as u32, y)[3] < 160))
                    .context("ear overlaps case in still")?;
                for row in image.as_mut().chunks_exact_mut(4 * width) {
                    if i == 2 {
                        row[4 * split..].fill(0);
                    } else {
                        row[..4 * split].fill(0);
                    }
                }
            }
            image.save(out.join(format!("{id}-{side}.png")))?;
        } else {
            image.save(out.join(format!("{id}-{i:03}.png")))?;
        }
        previous = Some(image);
    }
    times.sort_unstable();
    println!(
        "{id} width={width} n={count} median={}µs p95={}µs",
        times[times.len() / 2],
        times[times.len() * 95 / 100]
    );
    Ok(())
}
