'use strict';

const one = selector => document.querySelector(selector);
const all = selector => [...document.querySelectorAll(selector)];
const icon = id => `<svg aria-hidden="true"><use href="#${id}"/></svg>`;
const release = window.auricleRelease;
let english = new URLSearchParams(location.search).get('lang') === 'en';
const tr = (ru, en) => english ? en : ru;
const translations = all('[data-en]').map(el => [el, el.textContent]);
const figures = [
  ['pro3', 'AirPods Pro 3'], ['max', 'AirPods Max 2'], ['open', 'AirPods 5'],
  ['open3', 'AirPods 3'], ['classic', 'AirPods 2'], ['pro', 'AirPods Pro 2']
];
let selected = 'pro-3';
let arch = 'x86_64';

const showcase = one('.showcase');
const stage = one('.model-stage');
const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');
let current = 0;
let requested = 0;
let direction = 1;
let drag;
let exiting;

function modelImages(art, thumbnail = false) {
  const sides = art === 'max' ? ['left'] : ['left', 'right'];
  return sides.map(side => {
    const image = new Image();
    image.alt = '';
    image.draggable = false;
    if (thumbnail) {
      image.loading = 'lazy';
    } else {
      image.className = 'bud ' + side;
      image.fetchPriority = 'low';
    }
    image.src = art === 'max' ? 'assets/models/max.webp' : `assets/models/${art}-${side}.webp`;
    return image;
  });
}

const slides = figures.map(([art, name], index) => {
  const view = index ? document.createElement('div') : one('#product');
  if (index) {
    view.className = 'product';
    view.dataset.art = art;
    view.hidden = true;
    view.append(...modelImages(art));
    stage.append(view);
  }
  const slide = {name, view};
  // Keep the last complete pair visible while either image is loading.
  Promise.all([...view.children].map(image => image.decode())).then(() => {
    slide.ready = true;
    if (requested === index) selectModel();
  }, () => {
    slide.failed = true;
    if (requested === index) advance(direction);
  });
  return slide;
});

function selectModel() {
  const {view, name, ready} = slides[requested];
  if (current === requested || !ready) return;
  // Reverse in place or wait for the outgoing slide before showing the latest request.
  if (exiting && (exiting.view !== view || exiting.side !== direction)) return;
  const previous = slides[current].view;
  if (view.hidden) {
    view.style.setProperty('--side', direction);
    view.hidden = false;
    // Commit the starting transform before sliding the new model into place.
    view.getBoundingClientRect();
  }
  const exit = {view: previous, side: -direction};
  exiting = exit;
  previous.removeAttribute('id');
  previous.style.setProperty('--side', exit.side);
  view.id = 'product';
  current = requested;
  showcase.classList.toggle('headset', view.dataset.art === 'max');
  one('#model').textContent = name;

  function finish() {
    if (exiting !== exit) return;
    previous.hidden = true;
    exiting = null;
    selectModel();
  }
  // Reduced motion can skip the fade or cancel one that's already running.
  const fade = previous.getAnimations().find(animation => animation.transitionProperty === 'opacity');
  if (fade) fade.finished.then(finish, finish);
  else finish();
}

function advance(step) {
  direction = step;
  do {
    requested = (requested + step + slides.length) % slides.length;
  } while (requested !== current && slides[requested].failed);
  selectModel();
}
one('#prev').onclick = () => advance(-1);
one('#forward').onclick = () => advance(1);
showcase.onkeydown = event => {
  if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
    event.preventDefault();
    advance(event.key === 'ArrowRight' ? 1 : -1);
  }
};

showcase.onpointerdown = event => {
  if (!event.isPrimary || event.button !== 0 || event.target.closest('.pager')) return;
  showcase.setPointerCapture(event.pointerId);
  drag = {id: event.pointerId, x: event.clientX, y: event.clientY, limit: stage.clientWidth * .24};
};
showcase.onpointermove = event => {
  if (event.pointerId !== drag?.id || reducedMotion.matches) return;
  const dx = event.clientX - drag.x;
  if (!drag.active && Math.abs(dx) < Math.max(6, Math.abs(event.clientY - drag.y))) return;
  drag.active = true;
  const distance = Math.min(drag.limit, Math.abs(dx) * .6);
  stage.classList.add('dragging');
  stage.style.setProperty('--drag', Math.sign(dx) * distance + 'px');
};
function endDrag(event) {
  if (event.pointerId !== drag?.id) return;
  const dx = event.clientX - drag.x;
  const dy = event.clientY - drag.y;
  drag = null;
  stage.classList.remove('dragging');
  stage.style.removeProperty('--drag');
  if (event.type === 'pointerup' && Math.abs(dx) > Math.max(40, Math.abs(dy))) {
    advance(dx < 0 ? 1 : -1);
  }
}
showcase.onpointerup = showcase.onpointercancel = showcase.onlostpointercapture = endDrag;

const menu = one('#menu');
function toggleMenu(open) {
  one('#links').classList.toggle('open', open);
  menu.setAttribute('aria-expanded', open);
}
menu.onclick = () => {
  const open = menu.getAttribute('aria-expanded') !== 'true';
  toggleMenu(open);
  if (open) one('#links a').focus();
};
document.addEventListener('click', e => { if (!menu.contains(e.target)) toggleMenu(false); });
document.addEventListener('keydown', e => {
  if (e.key === 'Escape' && menu.getAttribute('aria-expanded') === 'true') {
    toggleMenu(false);
    menu.focus();
  }
});

const player = one('#player');
const video = one('video');
const videoError = one('#video-error');
const voices = all('[data-voice]');
const mainFilm = {path:'assets/demo', ru:'Auricle 2', en:'Auricle 2'};
const omarchyFilm = {
  path:'assets/omarchy/demo', ru:'Обзор плагина', en:'Plugin tour',
  chapters:[
    [0, 'Начало', 'Start'],
    [3, 'Заряд наушников и кейса', 'Earbud and case batteries'],
    [8, 'Громкость', 'Volume'],
    [12, 'Управление музыкой', 'Playback'],
    [19, 'Прозрачность', 'Transparency'],
    [23, 'Шумоподавление', 'Noise cancellation'],
    [26, 'Адаптивный режим', 'Adaptive mode'],
    [30, 'Распознавание разговора', 'Conversation Awareness'],
    [35, 'Пространственный звук', 'Spatial audio'],
    [38, 'Слежение за головой', 'Head tracking'],
    [42, 'Микрофон', 'Microphone'],
    [47, 'Музыка и звонки', 'Music and calls'],
    [50, 'Сохранённые профили', 'Saved profiles'],
    [54, 'Открыть Auricle', 'Open Auricle']
  ]
};
const chapters = one('#chapters');
let film = mainFilm;
let resumeAt = 0;
function showChapters(lang) {
  chapters.hidden = !film.chapters;
  if (chapters.hidden) return;
  chapters.disabled = true;
  chapters.lang = lang;
  chapters.ariaLabel = lang === 'ru' ? 'Перейти к главе' : 'Jump to chapter';
  const prompt = new Option(lang === 'ru' ? 'Главы' : 'Chapters', '');
  prompt.disabled = true;
  chapters.replaceChildren(prompt);
  for (const [seconds, ru, en] of film.chapters) {
    const time = '0:' + String(seconds).padStart(2,'0');
    chapters.add(new Option(time + '  ' + (lang === 'ru' ? ru : en), seconds));
  }
  chapters.selectedIndex = 0;
}
chapters.onchange = () => {
  video.currentTime = Number(chapters.value);
  chapters.selectedIndex = 0;
};
function playDemo(lang, restart) {
  const play = restart || !video.paused;
  const captions = video.textTracks[0]?.mode === 'showing';
  if (restart || video.ended) resumeAt = 0;
  else if (video.readyState) resumeAt = video.currentTime;
  for (const button of voices) button.setAttribute('aria-pressed', button.dataset.voice === lang);
  videoError.hidden = true;
  one('#video-title').lang = lang;
  one('#video-title').textContent = film[lang];
  showChapters(lang);
  video.lang = lang;
  const file = `${film.path}-${lang}`;
  video.src = file + '.mp4';
  const track = document.createElement('track');
  track.kind = 'captions';
  track.srclang = lang;
  track.label = lang === 'ru' ? 'Русский' : 'English';
  const captionsPath = file + '.vtt';
  const localCaptions = location.protocol === 'file:' && release?.captions?.[captionsPath];
  track.src = localCaptions ? 'data:text/vtt;charset=utf-8,' + encodeURIComponent(localCaptions) : captionsPath;
  video.replaceChildren(track);
  if (captions) track.track.mode = 'showing';
  video.onloadedmetadata = () => {
    if (resumeAt) video.currentTime = resumeAt;
    chapters.disabled = false;
  };
  if (play) video.play().catch(error => {
    // Changing languages or closing the dialog cancels an outstanding play request.
    if (error.name !== 'AbortError' && error.name !== 'NotAllowedError') showVideoError();
  });
}
function showVideoError() {
  if (!player.open || !video.hasAttribute('src')) return;
  videoError.querySelector('a').href = video.src;
  videoError.hidden = false;
}
video.onerror = showVideoError;
for (const button of voices) button.onclick = () => {
  if (video.lang !== button.dataset.voice || video.error) playDemo(button.dataset.voice, false);
};
function openFilm(selectedFilm) {
  film = selectedFilm;
  player.showModal();
  playDemo(document.documentElement.lang, true);
}
one('#demo').onclick = () => openFilm(mainFilm);
one('#om-film').onclick = event => {
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
  event.preventDefault();
  openFilm(omarchyFilm);
};
one('#close').onclick = () => player.close();
player.addEventListener('click', event => {
  if (event.target === player) player.close();
});
player.onclose = () => {
  video.pause();
  video.onloadedmetadata = null;
  video.removeAttribute('src');
  video.load();
};

function feature(button) {
  for (const pick of all('[data-screen]')) pick.setAttribute('aria-pressed', pick === button);
  one('#screen').src = `assets/${button.dataset.screen}-${document.documentElement.lang}.webp`;
  one('#screen').alt = button.querySelector('strong').textContent + tr(' в Auricle', ' in Auricle');
}
for (const button of all('[data-screen]')) button.onclick = () => feature(button);

function modelName(model) {
  return model.name.replace(' (Wireless Charging Case)', tr(' с беспроводной зарядкой', ' with wireless charging'));
}
function capabilities(id) {
  selected = id;
  const model = release.models.find(item => item.id === id);
  const {art, capabilities: caps} = model;
  for (const button of all('[data-id]')) button.setAttribute('aria-pressed', button.dataset.id === id);
  one('#mini').replaceChildren(...modelImages(art, true));
  const items = [tr('Заряд', 'Battery')];
  if (caps.ear_detection) items.push(tr('Автопауза', 'Auto-pause'));
  if (caps.noise_control) items.push(tr('Шумоподавление', 'Noise cancellation'));
  if (caps.adaptive_mode) items.push(tr('Адаптивный звук', 'Adaptive audio'));
  if (caps.head_tracking) items.push(tr('Движения головы · бета', 'Head tracking · beta'));
  one('#spec-title').textContent = modelName(model);
  one('#capabilities').innerHTML = items.map(text => `<li>${icon('check')}${text}</li>`).join('');
}
function showFamilies() {
  const root = one('#families');
  root.replaceChildren();
  for (const [kind, title] of [['airpods','AirPods'], ['airpods_pro','AirPods Pro'], ['airpods_max','AirPods Max']]) {
    const group = document.createElement('div');
    group.className = 'family';
    const heading = document.createElement('h3');
    heading.textContent = title;
    group.append(heading);
    for (const model of release.models.filter(m => m.kind === kind)) {
      const button = document.createElement('button');
      button.dataset.id = model.id;
      button.textContent = modelName(model).slice(title.length + 1);
      button.setAttribute('aria-label', modelName(model));
      button.onclick = () => capabilities(model.id);
      group.append(button);
    }
    root.append(group);
  }
  capabilities(selected);
}

const formats = {
  deb: ['ubuntu','Ubuntu / Debian','.deb', 'sudo apt install ./'],
  rpm: ['fedora','Fedora','.rpm', 'sudo dnf install ./'],
  arch: ['archlinux','Arch Linux / Omarchy','.pkg.tar.zst', 'sudo pacman -U ./'],
  appimage: ['appimage','AppImage','.AppImage', 'chmod +x ./']
};
const services = 'systemctl --user daemon-reload\nsystemctl --user enable --now auricled.service auricle-agent.service';
function copyButton(button, value) {
  button.onclick = async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      if (button.onclick !== copy) return;
      const original = button.innerHTML;
      button.innerHTML = icon('check') + tr('Скопировано', 'Copied');
      button.disabled = true;
      setTimeout(() => {
        if (button.onclick === copy) { button.innerHTML = original; button.disabled = false; }
      }, 1700);
    } catch {
      const selection = window.getSelection();
      selection.selectAllChildren(button.parentElement.querySelector('code') || button.querySelector('span'));
      button.title = tr('Нажмите Ctrl+C', 'Press Ctrl+C');
    }
  };
}
function expand(kind, open = true) {
  for (const row of all('.package')) {
    const active = row.id === 'file-' + kind && open;
    row.querySelector('.install-toggle').setAttribute('aria-expanded', active);
    row.querySelector('.instructions').hidden = !active;
  }
}
function packages() {
  const container = one('#packages');
  const opened = container.querySelector('.install-toggle[aria-expanded=true]')?.dataset.kind;
  container.replaceChildren();
  for (const [kind, [logo, title, extension, command]] of Object.entries(formats)) {
    const file = release.files[arch][kind];
    const size = (file.bytes / 1e6).toLocaleString(english ? 'en' : 'ru', {maximumFractionDigits:1});
    const portable = kind === 'appimage';
    const details = portable
      ? tr('Для подключения AirPods нужна запущенная служба auricled из полного пакета. Если FUSE недоступен, добавьте --appimage-extract-and-run при запуске.', 'AirPods require the auricled service from the full package. If FUSE is unavailable, run the AppImage with --appimage-extract-and-run.')
      : tr('Выполните в папке со скачанным файлом, затем откройте Auricle 2 из меню приложений.', 'Run in the folder containing the download, then open Auricle 2 from the applications menu.');
    const cmd = command + file.name + '\n' + (portable ? './' + file.name : services);
    const row = document.createElement('article');
    row.className = 'package';
    row.id = 'file-' + kind;
    row.innerHTML = `
      <div class="pkg-line">
        <div class="format"><img src="assets/icons/${logo}.svg" alt=""><div>
          <h3>${title}</h3><p>${size} ${tr('МБ','MB')} · ${portable ? tr('Только клиент','Client only') : tr('Полный пакет','Full package')}</p>
        </div></div>
        <button class="install-toggle" data-kind="${kind}" aria-expanded="false" aria-controls="how-${kind}">${tr('Установка','Install')}${icon('next')}</button>
        <a class="download" href="downloads/${file.name}" download="${file.name}">${icon('down')}${tr('Скачать','Download')} ${extension}</a>
      </div>
      <div class="instructions" id="how-${kind}" hidden>
        <p>${details}</p>
        <div class="terminal"><code>${cmd}</code><button aria-live="polite">${icon('copy')}${tr('Копировать','Copy')}</button></div>
        <button class="hash-link" aria-live="polite">${icon('copy')}SHA-256 <span>${file.sha256}</span></button>
      </div>`;
    const toggle = row.querySelector('.install-toggle');
    toggle.onclick = () => expand(kind, toggle.getAttribute('aria-expanded') !== 'true');
    row.querySelector('.download').onclick = () => expand(kind);
    copyButton(row.querySelector('.terminal button'), cmd);
    copyButton(row.querySelector('.hash-link'), file.sha256);
    container.append(row);
  }
  if (opened) expand(opened);
}
for (const link of all('[data-format]')) link.onclick = () => expand(link.dataset.format);
for (const button of all('[data-arch]')) {
  button.onclick = () => {
    arch = button.dataset.arch;
    for (const item of all('[data-arch]')) item.setAttribute('aria-pressed', item === button);
    if (release) packages();
    if (bundle !== 'plugin') chooseBundle(arch);
  };
}

let bundle = arch;
function chooseBundle(kind) {
  bundle = kind;
  for (const item of all('[data-bundle]')) item.setAttribute('aria-pressed', item.dataset.bundle === kind);
  const plugin = kind === 'plugin';
  const name = 'auricle-omarchy-' + kind;
  const label = plugin ? tr('Скачать плагин', 'Download plugin') :
    tr('Скачать комплект для ', 'Download bundle for ') + (kind === 'aarch64' ? 'ARM64' : 'x86_64');
  one('#om-download').href = 'downloads/' + name + '.tar.gz';
  one('#om-download span').textContent = label;
  const command = 'tar -xzf ' + name + '.tar.gz &&\n./' + name + '/install.sh ' + (plugin ? 'plugin' : 'install');
  one('#omarchy-install code').textContent = command;
  const copy = one('#omarchy-install .terminal button');
  copy.hidden = false;
  copy.disabled = false;
  copy.innerHTML = icon('copy') + tr('Копировать', 'Copy');
  copyButton(copy, command);
}

function showPanel() {
  const mode = one('[data-mode][aria-pressed=true]').dataset.mode;
  const theme = one('[data-theme][aria-pressed=true]');
  const file = 'assets/omarchy/' + document.documentElement.lang + '-' + theme.dataset.theme + '-' + mode;
  const img = one('.om-preview img');
  one('.om-preview source').srcset = file + '-mobile.webp';
  img.src = file + '.webp';
  const note = mode === 'anc'
    ? tr('Шумоподавление включено. Можно сосредоточиться на работе.', 'Noise cancellation is on. Settle into your work.')
    : tr('Прозрачность включена. Слышно коллегу за соседним столом.', 'Transparency is on. Hear your colleague without taking out your earbuds.');
  one('.om-caption').textContent = note;
  img.alt = theme.textContent + tr('. Левый наушник 87%, правый 92%, кейс 64%. ', '. Left 87%, right 92%, case 64%. ') + note;
}
for (const group of all('.om-group')) {
  group.hidden = false;
  const buttons = group.querySelectorAll('button');
  for (const button of buttons) button.onclick = () => {
    if (button.dataset.bundle) return chooseBundle(button.dataset.bundle);
    for (const item of buttons) item.setAttribute('aria-pressed', item === button);
    showPanel();
  };
}
one('.om-demo').hidden = false;
for (const link of all('a[href="#omarchy-install"], a[href="#om-guide"]')) {
  const details = one(link.hash);
  link.addEventListener('click', () => { details.open = true; });
  if (location.hash === link.hash) {
    one('#omarchy-install').open = true;
    details.open = true;
  }
}
function localize() {
  document.documentElement.lang = tr('ru', 'en');
  document.title = tr('Auricle 2 — AirPods на Linux', 'Auricle 2 — AirPods on Linux');
  for (const [el, ru] of translations) el.textContent = tr(ru, el.dataset.en);
  one('#language span').textContent = tr('RU', 'EN');
  one('#language').ariaLabel = tr('Switch to English', 'Переключить на русский');
  one('#menu').ariaLabel = tr('Меню','Menu');
  one('#close').ariaLabel = tr('Закрыть','Close');
  one('#voice').ariaLabel = tr('Язык видео','Video language');
  one('#om-film').href = `${omarchyFilm.path}-${document.documentElement.lang}.mp4`;
  one('#prev').ariaLabel = tr('Предыдущая модель','Previous model');
  one('#forward').ariaLabel = tr('Следующая модель','Next model');
  feature(one('[data-screen][aria-pressed=true]'));
  showPanel();
  chooseBundle(bundle);
  if (release) {
    all('.number').forEach(node => node.textContent = release.version);
    showFamilies();
    packages();
    one('#zip-size').textContent = `ZIP · ${Math.round(release.archiveBytes / 1e6)} ${tr('МБ', 'MB')}`;
    one('#fallback').hidden = true;
  } else {
    for (const id of ['#download .segment', '#checks', '.compat']) one(id).hidden = true;
  }
}
one('#language').onclick = () => {
  english = !english;
  localize();
  if (location.protocol === 'file:') return;
  const url = new URL(location.href);
  url.searchParams.set('lang', document.documentElement.lang);
  history.replaceState(null, '', url);
};
localize();
