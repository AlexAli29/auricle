// Keep device identity distinct from an array position, including on reconnect.
function address(value) {
  return typeof value === "string" && /^([0-9a-f]{2}:){5}[0-9a-f]{2}$/i.test(value) ? value.toUpperCase() : ""
}

function devices(data) {
  if (!data || !Array.isArray(data.devices) || data.devices.length > 64) return null
  const seen = {}
  const result = []
  for (const d of data.devices) {
    if (!d || d.paired !== true) continue
    const id = address(d.address)
    if (!id || seen[id]) return null
    seen[id] = true
    d.address = id
    d.name = plain(d.name || d.model) || "AirPods"
    d.connected = d.connected === true
    d.aap_connected = d.connected && d.aap_connected === true
    result.push(d)
  }
  return result
}

function plain(value) {
  return typeof value === "string" ? value.slice(0,128).replace(/[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/g, " ").trim() : ""
}

function supported(version) {
  const v = /^2\.(\d+)\.\d+/.exec(version)
  return !!v && Number(v[1]) >= 1
}

function modes(d) {
  if (!d?.aap_connected || !d.capabilities?.noise_control) return []
  const list = ["anc","transparency"]
  if (d.capabilities.adaptive_mode) list.push("adaptive")
  if (d.settings?.allow_off === "on") list.push("off")
  return list
}

function steppedStrength(d) {
  return d?.model_id === "pro-3" && [0,50,100].includes(d.levels?.adaptive_strength)
}

function confirmationTimeout(method) {
  if (method === "set_noise_mode") return 3000
  if (method === "set_device_setting" || method === "set_device_level") return 5000
  return 10000
}

function timeoutIssue(request) {
  if (request?.method !== "set_noise_mode") return "timeout"
  if (request.params.mode === "off") return "offUnavailable"
  return request.params.mode === "adaptive" ? "adaptiveTimeout" : "modeTimeout"
}

function battery(d, key) {
  const b = d?.battery?.[key]
  const valid = Number.isInteger(b?.level) && b.level >= 0 && b.level <= 100
  const live = valid && d.connected && b.present === true
  return {level: valid ? b.level : -1, live: !!live, charging: !!live && b.charging === true}
}

function parts(d) {
  return d?.model_kind === "airpods_max" ? ["left"] : ["left","case","right"]
}

function minimum(d) {
  const buds = parts(d).filter(k => k !== "case" && d?.ear?.[k] !== "in_case")
  if (!buds.length) return -1
  const values = buds.map(k => battery(d,k))
  return values.every(b => b.live) ? Math.min(...values.map(b => b.level)) : -1
}

function wear(d) {
  if (!d?.aap_connected || !d.ear || d.model_kind === "airpods_max") return ""
  const roles = [d.ear.primary,d.ear.secondary]
  if (roles.every(p => p === "in_case")) return "bothCase"
  if (roles.every(p => p === "in_ear")) return "bothEar"
  if (roles.includes("in_ear") && roles.some(p => ["out_of_ear","in_case","disconnected"].includes(p))) return "oneEar"
  return ""
}

function art(d) {
  const id = d?.model_id || ""
  if (d?.model_kind === "airpods_max") return "max"
  if (id === "pro-3") return "pro3"
  if (id === "pro-1") return "pro1"
  if (/^pro-2(-usbc)?$/.test(id)) return "pro"
  if (/^airpods-[12]$/.test(id)) return "classic"
  if (id === "airpods-3") return "open3"
  if (/^airpods-(4(-anc)?|5(-wireless)?)$/.test(id)) return "open"
  return ""
}

// PipeWire can replace a node during a profile switch. Never fall back to
// the system output and refuse two playback sinks for the same accessory.
function sink(nodes, id) {
  if (!address(id)) return null
  const prefix = "BLUEZ_OUTPUT." + address(id).replace(/:/g, "_")
  let found = null
  for (const n of nodes) {
    if (!n?.isSink || n.isStream) continue
    const name = String(n.name).toUpperCase()
    if (name !== prefix && !name.startsWith(prefix+".")) continue
    if (found) return null
    found = n
  }
  return found
}

function motionHint(spatial) {
  if (spatial?.tracking) return "trackingActive"
  switch (spatial?.calibration) {
  case "waiting": return "motionWaiting"
  case "ready": return "motionReady"
  case "turn": return "turnLeft"
  case "return": return "faceForward"
  default: return "uncalibrated"
  }
}

function matches(pending, d, spatial) {
  if (!pending || !d || d.address !== pending.address) return false
  const p = pending.params
  switch (pending.method) {
  case "connect_device": return d.connected
  case "disconnect_device": return !d.connected
  case "set_noise_mode": return d.aap_connected && d.noise_mode === p.mode
  case "set_device_setting": return d.aap_connected && d.settings?.[p.key] === (p.enabled ? "on" : "off")
  case "set_device_level": return d.aap_connected && d.levels?.[p.key] === p.value
  case "set_audio_profile": return d.audio_profile === p.profile
  case "spatial_calibrate":
    return spatial?.mode === "tracked" && spatial.active && address(spatial.address) === d.address &&
      (p.action === "center" ? spatial.tracking === true : ["turn","return","calibrated"].includes(spatial.calibration))
  case "set_spatial_audio": return spatial?.mode === p.mode && (p.mode === "off" || address(spatial.address) === d.address && spatial.active === true)
  default: return false
  }
}

function profiles(json, d) {
  let rules
  try { rules = JSON.parse(json)?.profiles?.[d.address] } catch (_) { return [] }
  if (!rules) return []
  const list = []
  for (const name of ["Music","Cinema","Gaming","Calls","Focus","Workout","Custom"]) {
    const p = rules[name]
    if (!p || (!p.noise && !p.profile) || (p.noise && !modes(d).includes(p.noise)) ||
        (p.profile && !["a2dp","hfp"].includes(p.profile))) continue
    list.push({name:name, noise:p.noise, profile:p.profile})
  }
  return list
}
