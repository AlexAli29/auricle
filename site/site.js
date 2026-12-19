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
let current = 0;
let selected = 'pro-3';
let arch = 'x86_64';

function renderModel(index) {
  current = (index + figures.length) % figures.length;
  const [art, name] = figures[current];
  const product = one('#product');
  const max = art === 'max';
  product.dataset.art = art;
  one('.bud.left').src = max ? 'assets/models/max.webp' : `assets/models/${art}-left.webp`;
  if (!max) one('.bud.right').src = `assets/models/${art}-right.webp`;
  one('.reading.left').hidden = max;
  one('.reading.right b').hidden = max;
  one('#model').textContent = name;
  product.classList.remove('reveal');
  requestAnimationFrame(() => requestAnimationFrame(() => product.classList.add('reveal')));
}
one('#prev').onclick = () => renderModel(current - 1);
one('#forward').onclick = () => renderModel(current + 1);
one('.showcase').onkeydown = event => {
  if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
    event.preventDefault();
    renderModel(current + (event.key === 'ArrowRight' ? 1 : -1));
  }
};
let startX;
one('.showcase').onpointerdown = e => { startX = e.clientX; };
one('.showcase').onpointerup = e => {
  if (Math.abs(startX - e.clientX) > 45) renderModel(current + (e.clientX < startX ? 1 : -1));
  startX = undefined;
};
one('.showcase').onpointercancel = () => { startX = undefined; };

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
let resumeAt = 0;
function playDemo(lang, restart) {
  const play = restart || !video.paused;
  const captions = video.textTracks[0]?.mode === 'showing';
  if (restart || video.ended) resumeAt = 0;
  else if (video.readyState) resumeAt = video.currentTime;
  for (const button of voices) button.setAttribute('aria-pressed', button.dataset.voice === lang);
  videoError.hidden = true;
  video.lang = lang;
  video.src = `assets/demo-${lang}.mp4`;
  const track = document.createElement('track');
  track.kind = 'captions';
  track.srclang = lang;
  track.label = lang === 'ru' ? 'Русский' : 'English';
  track.src = `assets/demo-${lang}.vtt`;
  video.replaceChildren(track);
  if (captions) track.track.mode = 'showing';
  video.onloadedmetadata = () => {
    if (resumeAt) video.currentTime = resumeAt;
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
one('#demo').onclick = () => {
  player.showModal();
  playDemo(document.documentElement.lang, true);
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
  one('#mini').replaceChildren(...(art === 'max' ? ['max'] : [art + '-left', art + '-right']).map(file => {
    const image = new Image();
    image.alt = '';
    image.src = `assets/models/${file}.webp`;
    image.loading = 'lazy';
    return image;
  }));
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
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText(value);
      const original = button.innerHTML;
      button.innerHTML = icon('check') + tr('Скопировано', 'Copied');
      button.disabled = true;
      setTimeout(() => {button.innerHTML = original; button.disabled = false;}, 1700);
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
  };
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
  one('#prev').ariaLabel = tr('Предыдущая модель','Previous model');
  one('#forward').ariaLabel = tr('Следующая модель','Next model');
  feature(one('[data-screen][aria-pressed=true]'));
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
