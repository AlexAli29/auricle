// Test the pure functions loaded by Quickshell with the same catalogue as GPUI.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const directory = path.join(__dirname, '../integrations/omarchy');
const model = {};
vm.runInNewContext(readFileSync(path.join(directory, 'Model.js'), 'utf8'), model);
const address = '02:00:00:00:00:01';
const other = '02:00:00:00:00:02';
const live = {address, paired:true, connected:true, aap_connected:true};
const catalog = require('../internal/airpods/models.json');

test('Pro 3 strength, pending feedback and timeouts follow device reports', () => {
  const device = {...live, model_id:'pro-3', levels:{adaptive_strength:50}, noise_mode:'off'};
  assert.deepEqual([0,25,50,75,100].map(value =>
    model.steppedStrength({...device,levels:{adaptive_strength:value}})), [true,false,true,false,true]);
  assert.equal(model.steppedStrength({...device,model_id:'pro-2'}),false);
  const request={address,method:'set_noise_mode',params:{mode:'adaptive'}};
  assert.equal(model.matches(request,device),false);
  assert.equal(model.matches(request,{...device,noise_mode:'adaptive'}),true);
  assert.equal(model.confirmationTimeout(request.method),3000);
  assert.equal(model.timeoutIssue(request),'adaptiveTimeout');
  assert.equal(model.timeoutIssue({...request,params:{mode:'off'}}),'offUnavailable');
  assert.equal(model.confirmationTimeout('set_device_level'),5000);
  assert.equal(model.confirmationTimeout('connect_device'),10000);
});

test('Off needs an explicit permission for both buttons and saved profiles', () => {
  const d = {...live,model_id:'pro-3',capabilities:{noise_control:true,adaptive_mode:true},noise_mode:'off'};
  const prefs = JSON.stringify({profiles:{[address]:{Music:{noise:'off'}}}});
  for (const setting of [undefined, null, {}, {allow_off:'off'}, {allow_off:'unknown'}, {allow_off:true}]) {
    d.settings = setting;
    assert.deepEqual([...model.modes(d)],['anc','transparency','adaptive']);
    assert.equal(model.profiles(prefs,d).length,0);
  }
  d.settings = {allow_off:'on'};
  assert.deepEqual([...model.modes(d)],['anc','transparency','adaptive','off']);
  assert.equal(model.profiles(prefs,d).length,1);
  d.aap_connected = false;
  assert.equal(model.modes(d).length,0);
});

test('the catalogue and device reports bound listening controls', () => {
  for (const item of catalog) {
    const d = {...live, model_kind:item.kind, model_id:item.id, capabilities:item.capabilities};
    assert.ok(model.art(d), item.id);
    assert.equal(model.modes(d).includes('anc'), !!item.capabilities.noise_control);
    assert.equal(model.modes(d).includes('adaptive'), !!item.capabilities.adaptive_mode);
    assert.equal(model.parts(d).length, item.kind === 'airpods_max' ? 1 : 3);
    d.settings = {allow_off:'off'};
    assert.ok(!model.modes(d).includes('off'));
    d.aap_connected = false;
    assert.equal(model.modes(d).length, 0);
  }
  assert.equal(model.art({model_id:'../../other'}), '');
});

test('a missing case never changes the bar, 0 is not unknown, and partial data stays partial', () => {
  const d = {...live, battery:{left:{level:0,present:true}, right:{level:100,present:true},
    case:{level:20,present:false,charging:true}}};
  assert.equal(model.battery(d,'case').level, 20);
  assert.equal(model.battery(d,'case').charging, false);
  assert.equal(model.minimum(d), 0);
  d.battery.left.present = false;
  assert.equal(model.minimum(d), -1);
  d.ear = {primary:'in_case',secondary:'in_ear'};
  assert.equal(model.wear(d), 'oneEar');
  assert.equal(model.minimum(d), -1);
  d.ear.left = 'in_case';
  assert.equal(model.minimum(d), 100);
  d.ear.right = 'in_case';
  assert.equal(model.minimum(d), -1);
  assert.equal(model.battery(d,'missing').level, -1);
});

test('command confirmation is scoped to the selected pair and reported value', () => {
  const p = {address, method:'set_noise_mode',params:{mode:'anc'}};
  const d = {...live,noise_mode:'anc'};
  assert.ok(!model.matches(p,{...d,address:other}));
  assert.ok(!model.matches(p,{...d,noise_mode:'adaptive'}));
  assert.ok(!model.matches(p,{...d,aap_connected:false}));
  assert.ok(model.matches(p,d));
  p.method = 'set_spatial_audio';
  p.params.mode = 'tracked';
  const spatial = {mode:'tracked',active:true,address:other};
  assert.ok(!model.matches(p,d,spatial));
  assert.ok(model.matches(p,d,{...spatial,address}));
});

test('no system speaker, input, stream or ambiguous address can take a volume write', () => {
  const sink = {name:'bluez_output.02_00_00_00_00_01.1',isSink:true};
  assert.equal(model.sink([sink],address),sink);
  assert.equal(model.sink([sink],other),null);
  assert.equal(model.sink([sink,sink],address),null);
  for (const extra of [{isStream:true},{isSink:false},{name:'alsa_output.1'},{name:'bluez_output.02_00_00_00_00_010'}])
    assert.equal(model.sink([{...sink,...extra}],address),null);
});

test('limit untrusted data and keep local profiles address-specific', () => {
  assert.ok(model.supported('2.1.0'));
  assert.ok(model.supported('2.2.0'));
  assert.ok(model.supported('2.2.1'));
  assert.ok(model.supported('2.2.2'));
  assert.ok(!model.supported('0.1.0'));
  assert.ok(!model.supported('3.0.0'));
  assert.equal(model.devices({devices:Array(65).fill(live)}),null);
  assert.equal(model.devices({devices:[live,live]}),null);
  assert.equal(model.devices({devices:[{...live,address:'$(id)'}]}),null);
  const d = model.devices({devices:[{...live, name:'<b>🎧</b>\n'.repeat(100)}]})[0];
  assert.ok(d.name.length <= 128 && !d.name.includes('\n'));
  const json = JSON.stringify({profiles:{[address]:{Focus:{noise:'anc'},Calls:{profile:'hfp'},
    Music:{profile:'invalid'}},[other]:{Gaming:{profile:'a2dp'}}}});
  const profiles = model.profiles(json,d);
  assert.equal(profiles.length,1);
  assert.equal(profiles[0].name,'Calls');
});

test('English and Russian labels stay in sync', () => {
  const keys = lang => Object.keys(require(path.join(directory,'i18n',lang+'.json'))).sort();
  assert.deepEqual(keys('ru'), keys('en'));
});

test('motion guide follows the selected device and waits for confirmed tracking', () => {
  const request = {method:'spatial_calibrate',address,params:{action:'guided'}};
  const s = {mode:'tracked',active:true,tracking:false,address,calibration:'ready'};
  assert.equal(model.motionHint(s),'motionReady');
  assert.equal(model.matches(request,live,s),false);
  s.calibration = 'turn';
  assert.equal(model.matches(request,live,s),true);
  assert.equal(model.matches(request,live,{...s,address:other}),false);
  assert.equal(model.motionHint(s),'turnLeft');
  assert.equal(model.motionHint({...s,calibration:'return'}),'faceForward');
  request.params.action='center';
  assert.equal(model.matches(request,live,s),false);
  assert.equal(model.motionHint({...s,calibration:'waiting'}),'motionWaiting');
  assert.equal(model.matches(request,live,{...s,tracking:true}),true);
});
