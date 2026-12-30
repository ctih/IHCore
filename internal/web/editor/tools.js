// What the menus of the editor offer around a project: a new one, its details, lists to print,
// and finding a wireless product by using it.

import { doc, T, pick, say, act, ask, choose, nameOf, place, svg, select, setOpen, terminal, addr, isOut, wired, serial, isRes, isThing, isRoom, hueEnds, picture, setSerial, setDoc, saveFile, leave, visible } from './project.js';
import { emptyProject, details, setDetails, PARTS } from './details.js';
import { PRODUCTS } from './products.js';

// ---- a new project ----

export async function newProject() {
  if (!await leave()) return;
  let text = '', name = '';
  const r = await ask(T('new_project'), `<p>${T('new_project_text')}</p><label class="pe-l">${T('d_name')} (${T('d_customer')})<input type="text" maxlength="120" id="pe-nn"></label>
    <label class="pe-l">${T('new_rooms')}<textarea id="pe-nr" rows="7" maxlength="4000" placeholder="${escAttr(T('new_rooms_ph'))}"></textarea></label>`,
  [['yes', T('new_make')], ['no', T('cancel'), 'sec']], d => { d.querySelector('#pe-nn').oninput = e => { name = e.target.value; }; d.querySelector('#pe-nr').oninput = e => { text = e.target.value; }; d.querySelector('#pe-nn').focus(); });
  if (!r) return;
  const v = emptyProject({ rooms: text.split('\n'), last: doc?.last || 0 });
  if (name.trim()) { setDetails(v, { customer: { name } }); v.done = []; v.saved = -1; }
  setDoc(v); say(T('new_made'), 'ok');
}

// ---- project details ----

export async function projectDetails() {
  const was = details(doc), id = (p, f) => `pe-d-${p}-${f}`; let now = null;
  const field = (p, f) => f === 'description' ? `<textarea id="${id(p, f)}" rows="3" maxlength="2000">${esc(was[p][f])}</textarea>`
    : `<input type="text"${f === 'email' ? ' inputmode="email"' : f.endsWith('phone') ? ' inputmode="tel"' : ''} id="${id(p, f)}" maxlength="200" autocomplete="off" value="${escAttr(was[p][f])}">`;
  const r = await ask(T('details'), `<p class="pe-info">${T('details_note')}</p><div class="pe-det">${PARTS.map(p => `<fieldset><legend>${T('d_' + p.key)}</legend>${p.fields.map(f => `<div class="pe-f"><label for="${id(p.key, f)}">${T('d_' + f)}</label>${field(p.key, f)}</div>`).join('')}</fieldset>`).join('')}</div>`,
    [['yes', T('take')], ['no', T('cancel'), 'sec']], d => {
      d.classList.add('wide'); const read = () => { now = Object.fromEntries(PARTS.map(p => [p.key, Object.fromEntries(p.fields.map(f => [f, d.querySelector('#' + id(p.key, f)).value]))])); };
      d.addEventListener('input', read); d.querySelector('input').focus();
    });
  if (r && now) act(() => setDetails(doc, now));
}

// ---- lists to print ----

const attr = (n, a) => (n && doc.attr(n, a) || '').trim();
const own = n => attr(n, 'note').replace(/\s+/g, ' ');
const at = r => addr(r) ? terminal(addr(r), isOut(r)) : '\u2013';

// Each list gives its columns and its parts: [heading, rows].
const LISTS = {
  products: () => ({
    cols: ['position', 'product', 'connected', 'doc_tag', 'power_group', 'note'],
    parts: rooms(n => n.tag.startsWith('product_'), n => [nameOf(n), doc.name(n), n.tag === 'product_airlink' ? serial(n).toUpperCase() || T('no_serial') : n.tag === 'product_rs485_led_dimmer' ? attr(n, 'serialnumber') : [...doc.walk(n)].filter(wired).map(at).join(', '), attr(n, 'documentation_tag'), attr(n, 'power_group'), own(n)]),
  }),
  addresses: () => {
    const all = [...doc.walk()].filter(r => wired(r) && doc.owner(r)), by = out => all.filter(r => isOut(r) === out && addr(r)).sort((a, b) => addr(a) - addr(b));
    const line = r => { const o = doc.owner(r); return [at(r), String(addr(r) || ''), nameOf(doc.room(r)), nameOf(o), nameOf(r), attr(r, 'cable_colour'), attr(o, 'cablenumber')]; };
    const none = all.filter(r => !addr(r));
    return { cols: ['terminal', 'address', 'room', 'product', 'resource', 'cable_colour', 'cablenumber'], parts: [[T('inputs'), by(false).map(line)], [T('outputs'), by(true).map(line)], [T('no_addr'), none.map(line)]] };
  },
  cables: () => ({
    cols: ['cablenumber', 'cabletype', 'position', 'product', 'terminals', 'power_group', 'doc_tag'],
    parts: rooms(n => n.tag === 'product_dataline', n => [attr(n, 'cablenumber'), attr(n, 'cabletype'), nameOf(n), doc.name(n), [...doc.walk(n)].filter(wired).map(r => at(r) + (attr(r, 'cable_colour') ? ` ${attr(r, 'cable_colour')}` : '')).join(', '), attr(n, 'power_group'), attr(n, 'documentation_tag')]),
  }),
  links: () => ({
    cols: ['from', 'to', 'scene_value'],
    parts: doc.rooms().map(g => [nameOf(g), [...doc.walk(g)].filter(isRes).flatMap(r => [
      ...doc.links(r).filter(l => l.out && l.other).map(l => [place(r, g), place(l.other, g), sceneValue(l)]),
      ...hueEnds(r).map(h => h.text[0] === '\u2190' ? [h.text.slice(2), place(r, g), ''] : [place(r, g), h.text.slice(2), ''])])]),
  }),
};
function sceneValue(l) {
  const v = !l.scene ? null : l.here.tag === 'scene_link' ? l.there : l.here;
  return !v ? '' : v.tag === 'scene_dimmer' ? `${Number(doc.attr(v, 'dimming_value')) || 0} %` : T(doc.attr(v, 'relay_value') === 'on' ? 'on' : 'off');
}
const rooms = (test, line) => doc.rooms().map(g => [nameOf(g), g.kids.filter(n => isThing(n) && test(n)).map(line)]);

function table(kind) {
  const { cols, parts } = LISTS[kind](), full = parts.filter(p => p[1].length);
  // A column that is empty everywhere only takes room.
  const use = cols.map((c, i) => full.some(p => p[1].some(r => r[i])) ? i : -1).filter(i => i >= 0);
  return { heads: use.map(i => T(cols[i])), parts: full.map(([h, rows]) => [h, rows.map(r => use.map(i => r[i]))]) };
}
function html(kind) {
  const t = table(kind);
  if (!t.parts.length) return `<p>${T('list_empty')}</p>`;
  return `<table><thead><tr>${t.heads.map(h => `<th scope="col">${esc(h)}</th>`).join('')}</tr></thead>${t.parts.map(([h, rows]) => `<tbody><tr class="g"><th colspan="${t.heads.length}" scope="rowgroup">${esc(h)}</th></tr>${rows.map(r => `<tr>${r.map(c => `<td>${esc(c)}</td>`).join('')}</tr>`).join('')}</tbody>`).join('')}</table>`;
}
function csv(kind) {
  // A cell that begins like a formula would be one in a spreadsheet.
  const t = table(kind), cell = s => `"${(/^[=+@\t\r-]/.test(s) ? "'" : '') + s.replaceAll('"', '""')}"`;
  return '\ufeff' + [[T('room_or_part'), ...t.heads], ...t.parts.flatMap(([h, rows]) => rows.map(r => [h, ...r]))].map(r => r.map(cell).join(';')).join('\r\n') + '\r\n';
}

export async function printLists() {
  let kind = 'products';
  await ask(T('print_title'), `<div class="pe-seg" role="tablist">${Object.keys(LISTS).map(k => `<button role="tab" data-k="${k}">${T('list_' + k)}</button>`).join('')}</div><div class="pe-list" tabindex="0"></div>`,
    [['no', T('close'), 'sec']], d => {
      d.classList.add('wide');
      const show = () => { d.querySelectorAll('[data-k]').forEach(b => b.setAttribute('aria-selected', b.dataset.k === kind)); const e = d.querySelector('.pe-list'); e.innerHTML = html(kind); e.scrollTop = 0; e.setAttribute('aria-label', T('list_' + kind)); };
      const bar = d.querySelector('.actions'); bar.insertAdjacentHTML('afterbegin', `<button type="button" data-p>${T('print')}</button><button type="button" class="sec" data-c>${T('as_csv')}</button>`);
      d.addEventListener('click', e => {
        const b = e.target.closest('button'); if (!b) return;
        if (b.dataset.k) { kind = b.dataset.k; show(); }
        if ('p' in b.dataset) paper(kind);
        if ('c' in b.dataset) saveFile(new TextEncoder().encode(csv(kind)), `${T('list_' + kind).toLowerCase()}.csv`, 'text/csv');
      });
      show();
    });
}

// paper prints only the list: the page is hidden meanwhile.
function paper(kind) {
  const all = details(doc), who = p => ['name', 'address', 'zipcode', 'city', 'phone', 'mobilephone', 'email'].map(f => all[p][f]).filter(Boolean).join(', ');
  const e = document.createElement('section'); e.className = 'pe-paper';
  e.innerHTML = `<h1>${T('list_' + kind)}</h1><p>${[['d_customer', who('customer')], ['d_installer', who('installer')], ['d_number', all.project.number], ['d_drawing', all.project.drawing], ['printed', new Date().toLocaleString(locale(), { dateStyle: 'long', timeStyle: 'short' })]].filter(x => x[1]).map(([k, v]) => `<span><b>${T(k)}:</b> ${esc(v)}</span>`).join('<br>')}</p>${html(kind)}`;
  document.body.append(e); document.body.classList.add('pe-printing');
  const title = document.title; document.title = T('list_' + kind);
  addEventListener('afterprint', () => { e.remove(); document.body.classList.remove('pe-printing'); document.title = title; }, { once: true });
  print();
}

// ---- wireless products ----

const typeOf = p => parseInt((p?.set?.device_type || '').replace('_0x', ''), 16) || 0;

// findRadio opens the controller for new wireless products and lets the user take the one that
// answers: as the serial number of n, or as a new product in a room.
export async function findRadio(n) {
  const room = isRoom(n) ? n : null, want = room ? 0 : parseInt((doc.raw(n, 'device_type') || '').replace('_0x', ''), 16) || 0;
  const send = action => fetch('api/wireless/pair', { method: 'POST', headers: JH, body: JSON.stringify({ action }) }).then(async r => { if (!r.ok) throw new Error(await r.text()); });
  let mine = false, got = null, list = [], timer = 0;
  try {
    const w = await getJSON('api/wireless'); if (!w.supported) { say(T('radio_none'), 'err'); return; }
    if (!w.pairing) { await send('start'); mine = true; }
  } catch (e) { say(String(e.message || e), 'err'); return; }
  const used = new Set([...doc.walk()].filter(x => x.tag === 'product_airlink').map(serial).filter(Boolean)), key = s => s.toLowerCase().replace(/^0+/, '');
  const kinds = t => PRODUCTS.filter(p => p.tag === 'product_airlink' && typeOf(p) === t);
  const kind = t => kinds(t).map(p => pick(p.name)).join(' / ') || T('radio_unknown');
  const r = await ask(T(room ? 'radio_add' : 'radio_find'), `<p>${T('radio_text')}</p><p class="pe-info" role="status"></p><div class="pe-choice"></div>`, [['no', T('close'), 'sec']], (d, end) => {
    const box2 = d.querySelector('.pe-choice'), info = d.querySelector('.pe-info'); let was = '';
    const look = async () => {
      let w; try { w = await getJSON('api/wireless'); } catch { info.textContent = T('live_wait'); return; }
      if (!d.isConnected) return;
      const held = new Set((w.devices || []).filter(x => x.down?.length).map(x => x.serial)), heard = x => x.new || held.has(x.serial) ? 0 : 1;
      list = (w.devices || []).filter(x => !used.has(key(x.serial)) && (x.last_seen || x.new)).sort((a, b) => heard(a) - heard(b) || (a.last_seen < b.last_seen ? 1 : -1));
      info.innerHTML = w.pairing ? `<i class="pe-seek"></i>${T('radio_seek')}` : `${T('radio_over')} <button class="sec" data-again>${T('radio_again')}</button>`;
      const html = list.map((x, i) => {
        const other = want && x.type && x.type !== want, p = kinds(x.type)[0], pic = p ? picture(p.set.product_identifier, p.set.icon, true) : 'radio', off = other || room && !p;
        return `<button data-i="${i}"${off ? ' disabled' : ''}>${svg(pic)}<span><b>${esc(x.type ? kind(x.type) : T('radio_unknown'))}${heard(x) ? '' : ` <em>${T('radio_now')}</em>`}</b><small>${esc(x.serial)}${/^Device /.test(x.name) ? '' : ' \u00b7 ' + esc(x.name)}${other ? ' \u00b7 ' + T('radio_other') : ''}</small></span></button>`;
      }).join('') || `<p class="pe-empty">${T('radio_wait')}</p>`;
      if (html !== was) { const f = document.activeElement?.dataset?.i, s = f && list.at(f)?.serial; was = html; box2.innerHTML = html; if (s) box2.querySelector(`[data-i="${list.findIndex(x => x.serial === s)}"]`)?.focus(); }
    };
    d.addEventListener('click', async e => {
      const b = e.target.closest('button'); if (!b) return;
      if (b.dataset.i) { got = list[b.dataset.i]; end('yes'); }
      if ('again' in b.dataset) { try { await send('start'); mine = true; } catch (x) { info.textContent = x.message; } look(); }
    });
    look(); timer = setInterval(look, 1500);
  });
  clearInterval(timer);
  if (mine) send('stop').catch(() => {});
  if (!r || !got || !visible()) return;
  if (!room) { setSerial(n, got.serial); say(T('radio_done', { n: nameOf(n) }), 'ok'); return; }
  const ps = kinds(got.type), p = ps.length > 1 ? await choose(T('radio_which'), ps.map(x => ({ value: x, name: pick(x.name) }))) : ps[0]; if (!p) return;
  const made = act(() => doc.addProduct(room, p, pick, { serialnumber: '_0x' + key(got.serial) }), T('radio_done', { n: pick(p.name) }));
  if (made) { setOpen(room, true); select(made.id, { reveal: true, focus: true }); }
}
