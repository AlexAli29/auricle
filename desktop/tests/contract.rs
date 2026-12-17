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

#[test]
fn simulation_never_executes_live_actions() {
    for args in [
        &["--sim", "--call", "disconnect_device"][..],
        &["--call", "ping", "--demo"],
        &["--replay", "test", "--waybar"],
        &["--record", "--sim"],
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
