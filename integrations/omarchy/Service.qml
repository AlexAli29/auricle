pragma ComponentBehavior: Bound
import QtQuick
import Quickshell
import Quickshell.Io
import "Model.js" as Model

// One service per shell, shared by all monitors. A new socket also creates
// a new parser, so a truncated line cannot survive into the next session.
Item {
  id: root
  visible: false
  property var devices: []
  property string selected: ""
  readonly property var device: devices.find(d => d.address === selected) ?? null
  property var spatial: ({})
  property string status: "offline"
  property string issue: ""
  property int threshold: 20
  property int serial: 0
  property int backoff: 500
  property var pending: null
  property string measuring: ""
  property int bpm: 0
  property double sampleTime: 0
  property int measureRequest: 0
  property int settingsRequest: 0
  property bool missingApp: false
  property var latest: null
  readonly property string runtime: Quickshell.env("XDG_RUNTIME_DIR")
  readonly property string socketPath: runtime ? runtime + "/auricle/ipc.sock" : ""
  readonly property bool available: status === "ready"

  function clearPending() {
    deadline.stop()
    pending = null
  }

  function reset() {
    refresh.stop()
    latest = null
    clearPending()
    measuring = ""
    bpm = 0
    sampleTime = 0
    measureRequest = 0
    expire.stop()
    handshake.stop()
    spatial = {}
    devices = []
    if (issue !== "install") issue = ""
    status = "offline"
  }

  function leave(connection) {
    if (link.item !== connection || !link.active) return
    link.active = false
    reset()
    retry.interval = backoff
    backoff = Math.min(30000, backoff * 2)
    retry.restart()
  }

  function reconnect() {
    retry.stop()
    link.active = false
    reset()
    backoff = 500
    retry.interval = 1
    retry.restart()
  }

  function send(method, params) {
    const socket = link.current?.transport
    if (!socket?.connected) return 0
    serial = serial >= 2147483647 ? 1 : serial + 1
    socket.write(JSON.stringify({id:serial, method:method, params:params}) + "\n")
    socket.flush()
    return serial
  }

  function select(id) {
    if (selected === id || !devices.some(d => d.address === id)) return
    stopMeasure()
    clearPending()
    selected = id
    issue = ""
  }

  function command(method, params, nextProfile) {
    if (!available || pending || !device) return
    // Consume queued reports before sending so they cannot acknowledge a write.
    const target = selected
    if (latest) flushState()
    if (!available || !device || target !== selected) return
    params.address = selected
    const request = send(method, params)
    if (!request) { issue = "offline"; return }
    issue = ""
    pending = {id:request, address:selected, method:method, params:params, next:nextProfile,
               access:device.aap_connected, accepted:false}
    deadline.interval = Model.confirmationTimeout(method)
    deadline.restart()
  }

  function apply(preset) {
    if (!device?.connected) return
    const profile = preset.profile !== device.audio_profile ? preset.profile : ""
    if (preset.noise && preset.noise !== device.noise_mode)
      command("set_noise_mode", {mode:preset.noise}, profile)
    else if (profile) command("set_audio_profile", {profile:profile})
  }

  function confirm() {
    if (!pending) return
    if (!device || selected !== pending.address ||
        (pending.method !== "connect_device" && pending.method !== "disconnect_device" &&
         (!device.connected || (pending.access && !device.aap_connected && pending.method !== "set_audio_profile")))) {
      clearPending()
      issue = "interrupted"
    } else if (pending.accepted && Model.matches(pending, device, spatial)) {
      const next = pending.next
      clearPending()
      if (next) command("set_audio_profile", {profile:next})
    }
  }

  function measure() {
    if (measuring) { stopMeasure(); return }
    if (!device?.aap_connected || !device.heart_rate_service || device.heart_rate_enabled) return
    measureRequest = send("set_heart_rate", {address:selected, enabled:true})
    if (measureRequest) {
      measuring = selected
      issue = ""
      sampleTime = Date.now()
      expire.interval = 12000
      expire.restart()
    }
  }

  function stopMeasure() {
    if (measuring) send("set_heart_rate", {address:measuring, enabled:false})
    measuring = ""
    measureRequest = 0
    sampleTime = 0
    bpm = 0
    expire.stop()
  }

  function update(data) {
    const list = Model.devices(data)
    if (!list || !Model.supported(data.daemon_version)) {
      stopMeasure()
      clearPending()
      devices = []
      status = "incompatible"
      return
    }
    backoff = 500
    status = data.bluetooth_powered === false ? "bluetoothOff" : "ready"
    if (issue === "install") issue = ""
    spatial = data.spatial || {}
    devices = list
    if (!list.some(d => d.address === selected)) {
      stopMeasure()
      clearPending()
      selected = list.find(d => d.connected)?.address || list[0]?.address || ""
      issue = ""
    }
    if (measuring && (!device?.aap_connected || !available)) stopMeasure()
    confirm()
  }

  function flushState() {
    refresh.stop()
    const snapshot = latest
    latest = null
    if (snapshot) update(snapshot)
  }

  function receive(connection, line) {
    if (connection !== link.item) return
    if (line.length > 1048576) { leave(connection); return }
    // Old daemons broadcast motion even to clients without a pose display.
    if (line.startsWith('{"event":"head",')) return
    let msg
    try { msg = JSON.parse(line) } catch (_) { leave(connection); return }
    if (!msg || typeof msg !== "object") { leave(connection); return }
    if (msg.event === "state") {
      if (handshake.running) {
        handshake.stop()
        send("set_head_events", {enabled:false})
        settingsRequest = send("get_settings", {})
      }
      // Coalesce bursts only while idle. Device/session transitions and
      // pending writes must be processed in order, including state before OK.
      const incoming = Array.isArray(msg.data?.devices) && msg.data.devices.length <= 64
        ? msg.data.devices.find(d => Model.address(d?.address) === selected) : null
      latest = msg.data
      if (pending || measuring || !available || !device || !incoming ||
          incoming.connected !== device.connected || incoming.aap_connected !== device.aap_connected ||
          msg.data.bluetooth_powered === false) {
        refresh.stop()
        latest = null
        update(msg.data)
      } else if (!refresh.running) refresh.start()
    } else if (msg.event === "settings" || msg.id === settingsRequest) {
      const value = (msg.data || msg.result)?.low_battery_threshold
      if (Number.isInteger(value)) threshold = Math.max(5, Math.min(value,50))
    } else if (msg.event === "heart_rate" && measuring && measuring === selected) {
      const s = msg.data
      const now = Date.now()
      if (Model.address(s?.address) === measuring && Number.isInteger(s.bpm) && s.bpm > 0 && s.bpm <= 255 &&
          s.timestamp_ms > sampleTime && s.timestamp_ms <= now && now - s.timestamp_ms < 3000) {
        sampleTime = s.timestamp_ms
        bpm = s.bpm
        expire.interval = 3000 - (now - sampleTime)
        expire.restart()
      }
    } else if (measureRequest && msg.id === measureRequest && msg.error) {
      stopMeasure()
      issue = "rejected"
    } else if (pending && msg.id === pending.id) {
      if (msg.error) {
        clearPending()
        issue = "rejected"
      } else {
        pending.accepted = true
        confirm()
      }
    } else if (msg.event === "error" && pending?.method === "connect_device" &&
               Model.address(msg.data?.address) === pending.address) {
      clearPending()
      issue = "rejected"
    }
  }

  Loader {
    id: link
    readonly property var current: item
    active: false
    sourceComponent: Item {
      id: connection
      property alias transport: stream
      Socket {
        id: stream
        path: root.socketPath
        onError: root.leave(connection)
        onConnectionStateChanged: if (!connected) root.leave(connection)
        parser: SplitParser {
          onRead: data => root.receive(connection, data)
        }
      }
    }
    onLoaded: {
      handshake.restart()
      current.transport.connected = true
    }
  }
  Timer { id: handshake; interval: 4500; onTriggered: root.leave(link.item) }
  Timer { id: refresh; interval: 50; onTriggered: root.flushState() }
  Timer { id: retry; onTriggered: link.active = root.socketPath !== "" }
  Timer {
    id: deadline
    onTriggered: {
      if (!root.pending) return
      root.issue = Model.timeoutIssue(root.pending)
      root.clearPending()
    }
  }
  Timer {
    id: expire
    onTriggered: { root.stopMeasure(); root.issue = "noSample" }
  }
  Component.onCompleted: link.active = socketPath !== ""

  // The launcher receives arguments separately. Only a validated address
  // ever crosses this boundary, never a Bluetooth name or a shell command.
  function openApp() {
    if (launcher.running || cooldown.running) return
    cooldown.restart()
    launcher.target = device ? selected : ""
    launcher.running = true
  }
  function install() {
    Quickshell.execDetached(["xdg-open", "https://alexali29.github.io/auricle/#download"])
  }
  function start() {
    if (!starter.running) starter.running = true
  }
  Timer { id: cooldown; interval: 2000 }
  Process {
    id: launcher
    property string target
    property string executable: "auricle-desktop"
    command: ["which", executable]
    onExited: code => {
      if (code !== 0 && executable === "auricle-desktop") {
        executable = Quickshell.env("HOME") + "/.local/bin/auricle-desktop"
        Qt.callLater(() => launcher.running = true)
        return
      }
      root.missingApp = code !== 0
      if (code === 0) {
        Quickshell.execDetached(["env", "-u", "MALLOC_CONF", "omarchy-launch-or-focus",
          "^dev\\.auricle\\.Desktop$", "--", executable].concat(target ? ["--device", target] : []))
      }
      executable = "auricle-desktop"
    }
  }
  Process {
    id: starter
    command: ["systemctl", "--user", "start", "auricled.service"]
    onExited: code => {
      if (code === 0) root.reconnect()
      else root.issue = "install"
    }
  }
}
