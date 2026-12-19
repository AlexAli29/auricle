use auricle_desktop::ipc::frame;
use serde_json::{Value, json};
use std::{
    fs,
    io::{BufReader, Write},
    os::unix::net::UnixListener,
    process::{Command, Stdio},
    time::Duration,
};

const BIN: &str = env!("CARGO_BIN_EXE_auricle-desktop");

#[cfg(feature = "simulator")]
#[test]
fn simulation_never_executes_live_actions() {
    for args in [
        &["--sim", "--call", "disconnect_device"][..],
        &["--studio", "--call", "disconnect_device"],
        &["--record", "--studio"],
        &["--call", "ping", "--demo"],
        &["--replay", "test", "--waybar"],
        &["--record", "--sim"],
        &["--model", "max-2", "--waybar"],
    ] {
        let out = Command::new(BIN).args(args).output().unwrap();
        assert!(!out.status.success());
        assert!(String::from_utf8_lossy(&out.stderr).contains("simulation cannot access"));
    }
}

#[test]
fn cli_correlates_replies_despite_push_events() {
    let dir = std::env::temp_dir().join(format!("auricle-cli-{}", std::process::id()));
    let socket = dir.join("auricle/ipc.sock");
    fs::create_dir_all(socket.parent().unwrap()).unwrap();
    let listener = UnixListener::bind(&socket).unwrap();
    let cli = Command::new(BIN)
        .env("XDG_RUNTIME_DIR", &dir)
        .args([
            "--call",
            "set_settings",
            r#"{"auto_pause":false,"low_battery_threshold":5}"#,
        ])
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let (mut c, _) = listener.accept().unwrap();
    c.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
    writeln!(c, "{}", json!({"event":"state","data":{"devices":[]}})).unwrap();
    let request = frame(&mut BufReader::new(&c)).unwrap();
    assert_eq!(request["method"], "set_settings");
    assert_eq!(request["params"]["auto_pause"], false);
    writeln!(c, "{}", json!({"id":4,"error":{"message":"unrelated"}})).unwrap();
    writeln!(
        c,
        "{}",
        json!({"event":"settings","data":request["params"]})
    )
    .unwrap();
    writeln!(
        c,
        "{}",
        json!({"id":request["id"],"result":request["params"]})
    )
    .unwrap();
    let output = cli.wait_with_output().unwrap();
    assert!(output.status.success());
    assert_eq!(
        serde_json::from_slice::<Value>(&output.stdout).unwrap(),
        request["params"]
    );
    fs::remove_file(&socket).unwrap();
    fs::remove_dir(socket.parent().unwrap()).unwrap();
    fs::remove_dir(dir).unwrap();
}

#[cfg(feature = "simulator")]
#[test]
fn model_selection_requires_a_local_simulator() {
    for args in [
        &["--model", "airpods-4"][..],
        &["--model", "pro-3", "--replay", "file"],
        &["--sim", "--model", "unknown"],
    ] {
        let out = Command::new(BIN).args(args).output().unwrap();
        assert!(!out.status.success());
        assert!(String::from_utf8_lossy(&out.stderr).contains("model"));
    }
}

#[cfg(not(feature = "simulator"))]
#[test]
fn production_has_no_fixture_modes() {
    let help = Command::new(BIN).arg("--help").output().unwrap();
    assert!(help.status.success());
    let help = String::from_utf8(help.stdout).unwrap();
    assert!(help.contains("--page pods|spatial|heart|profiles|tune|check]"));
    for name in [
        "--sim",
        "--demo",
        "--model",
        "--replay",
        "--studio",
        "--finish",
        "Simulator",
    ] {
        assert!(!help.contains(name));
    }
    for args in [
        &["--sim"][..],
        &["--demo"],
        &["--studio"],
        &["--finish", "orange"],
        &["--replay", "test"],
        &["--model", "max-2"],
        &["--page", "sim"],
        &["--call", "ping", "{}", "--sim"],
        &["--record", "--demo"],
    ] {
        let out = Command::new(BIN)
            .args(args)
            .env_remove("WAYLAND_DISPLAY")
            .env_remove("DISPLAY")
            .output()
            .unwrap();
        let message = String::from_utf8_lossy(&out.stderr);
        assert!(
            !out.status.success()
                && (message.contains("unknown") || message.contains("unexpected")),
            "{args:?}: {message}"
        );
    }
}

#[cfg(feature = "simulator")]
#[test]
fn demo_is_separate_from_the_test_panel_and_replay() {
    for args in [["--demo", "--page", "sim"], ["--demo", "--replay", "test"]] {
        let out = Command::new(BIN)
            .args(args)
            .env_remove("DISPLAY")
            .env_remove("WAYLAND_DISPLAY")
            .output()
            .unwrap();
        assert!(!out.status.success());
        let expected = if args[1] == "--page" {
            "use --sim for simulator controls"
        } else {
            "--demo cannot replay"
        };
        assert!(String::from_utf8_lossy(&out.stderr).contains(expected));
    }
}

#[cfg(feature = "simulator")]
#[test]
fn invalid_product_previews_fail_before_opening_a_window() {
    for args in [
        &["--studio", "--model", "max-2", "--finish", "silver"][..],
        &["--studio", "--demo"],
        &["--studio", "--replay", "missing"],
        &["--finish", "orange"],
    ] {
        let output = Command::new(BIN)
            .args(args)
            .env_remove("WAYLAND_DISPLAY")
            .env_remove("DISPLAY")
            .output()
            .unwrap();
        let stderr = String::from_utf8_lossy(&output.stderr);
        assert!(
            !output.status.success()
                && (stderr.contains("unknown finish") || stderr.contains("simulator source")),
            "{stderr}"
        );
    }
}
