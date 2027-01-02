// Generate a self-contained preview from the sanitized Discord responses in Go tests.
import { readFile, writeFile } from 'node:fs/promises';
import { resolve } from 'node:path';

const args = process.argv.slice(2);
const usage = 'Usage: node tools/ui-preview.mjs [input.json] [output.html]';
if (args.includes('--help') || args.includes('-h')) {
  console.log(usage);
  process.exit(0);
}
if (args.length > 2) {
  console.error(usage);
  process.exit(1);
}
const input = resolve(args[0] ?? 'docs/ui-payloads.json');
const output = resolve(args[1] ?? 'docs/ui-preview.html');
const data = JSON.stringify(JSON.parse(await readFile(input, 'utf8'))).replaceAll('<', '\\u003c');

function preview() {
  const get = id => document.getElementById(id);
  const fixtures = JSON.parse(get('fixtures').textContent);
  const state = get('state');
  function validate(payload) {
    if (payload?.embeds?.length !== 1 || typeof payload.embeds[0].title !== 'string') return false;
    const panel = /^panel:(alice|bob):\d+:[a-z-]+:\d{1,5}:[\w.-]+$/;
    return Array.isArray(payload.components) && payload.components.every(row =>
      Array.isArray(row.components) && row.components.every(c =>
        (c.type === 2 && c.style === 5 && !c.custom_id && /^https:\/\//.test(c.url)) ||
        (c.type === 2 && /^pvp:sample:[012]$/.test(c.custom_id)) ||
        ((c.type === 2 || c.type === 3) && panel.test(c.custom_id) && c.custom_id.length <= 100)));
  }
  // Link each sample card to its menu option using the focus control's ID.
  // The first card also has a shortcut in the toolbar, with an empty suffix.
  const cardSuffix = new Map();
  for (const [key, payload] of Object.entries(fixtures)) {
    if (!validate(payload)) throw new Error('Invalid sample payload: ' + key);
    if (key !== 'runner' && !key.startsWith('runner: ')) continue;
    const focus = payload.components.flatMap(row => row.components).find(c => c.custom_id?.includes(':focus:'));
    const id = focus?.custom_id.split(':').at(-1).split('.')[1];
    if (!id || cardSuffix.has(id)) throw new Error('Invalid sample card: ' + key);
    cardSuffix.set(id, key.slice('runner'.length));
  }
  const collection = (filter, page) => filter !== 'all' ? 'filter-' + filter : page ? 'collection-next' : 'collection';
  const help = (group, page) => group === 'start' ? 'help' : 'help-' + group + (page ? '-' + page : '');
  let back = 'collection';

  // Escape arbitrary Discord text at the DOM boundary. A Text node displays
  // angle brackets and ampersands literally, including inside bold spans.
  function escape(value) {
    return document.createTextNode(String(value ?? ''));
  }

  function element(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text) node.append(escape(text));
    return node;
  }

  function richText(cls, text = '') {
    const out = element('div', cls);
    for (const token of text.split(/(\*\*[^*]+\*\*|<t:\d+:R>|<@(?:alice|bob)>|`[^`]+`)/g)) {
      if (token.startsWith('**') && token.endsWith('**')) out.append(element('b', '', token.slice(2, -2)));
      else if (/^<@(?:alice|bob)>$/.test(token)) out.append(element('span', 'timestamp', token.slice(1, -1)));
      else if (token.startsWith('`') && token.endsWith('`')) out.append(element('code', '', token.slice(1, -1)));
      else if (/^<t:\d+:R>$/.test(token)) {
        const date = new Date(Number(token.split(':')[1]) * 1000);
        const time = date.toLocaleTimeString('vi-VN', {hour: '2-digit', minute: '2-digit', timeZone: 'Asia/Ho_Chi_Minh'});
        out.append(element('span', 'timestamp', time + ' giờ Việt Nam'));
      } else out.append(escape(token));
    }
    return out;
  }

  function embed(e) {
    const card = element('article', 'embed');
    card.append(element('h2', '', e.title));
    if (e.description) card.append(richText('description', e.description));
    if (e.fields?.length) {
      const fields = element('div', 'fields');
      for (const f of e.fields) {
        const field = element('div', f.inline ? 'field inline' : 'field');
        field.append(element('strong', '', f.name), richText('value', f.value));
        fields.append(field);
      }
      card.append(fields);
    }
    if (e.footer) card.append(element('div', 'footer', e.footer.text));
    return card;
  }

  function destination(action, page, data, value) {
    const [filter, runner, focus] = data.split('.');
    const suffix = id => cardSuffix.get(id);
    const raised = state.value.startsWith('raised-') ? 'raised-' : '';
    switch (action) {
      case 'webhelp': return 'help-web';
      case 'league': return 'league-' + filter;
      case 'team': return 'team-' + data;
      case 'pick': return 'team-' + (data === 'start' ? '' : data + '.') + value;
      case 'save': return 'saved-' + data;
      case 'pvp': return 'pvp-' + ['completed', 'declined', 'cancelled'][page];
      case 'collection': return runner || /^(raised-|runner|focus-|trained-)/.test(state.value) ? back : collection(filter, page);
      case 'collection-filter': return state.value === 'empty' ? 'empty' : collection(value, 0);
      case 'runner': back = state.value; return 'runner' + suffix(value);
      case 'focus': return raised + 'focus-' + value + suffix(runner);
      case 'practice': return raised + 'trained-' + focus + suffix(runner);
      case 'raise': return state.value.startsWith('trained-') ? 'raised-after-' + state.value.slice(8) : 'raised-runner';
      case 'help': return help(filter, page);
      case 'help-group': return help(value, 0);
      case 'daily': case 'claim': return 'success';
      default: return action;
    }
  }

  function control(c, client) {
    if (c.style === 5) {
      const button = element('button', '', c.label + ' ↗');
      button.dataset.action = 'source';
      button.dataset.filter = c.label;
      button.dataset.page = '0';
      button.onclick = () => { get('notice').textContent = 'Nguồn mẫu (ngoại tuyến): ' + c.url; };
      return button;
    }
    const [, , , action, page, data] = c.custom_id.startsWith('pvp:')
      ? ['', '', '', 'pvp', c.custom_id.split(':')[2], 'sample'] : c.custom_id.split(':');
    const item = element(c.type === 2 ? 'button' : 'select');
    item.dataset.action = action;
    item.dataset.page = page;
    item.dataset.filter = data.split('.')[0];
    item.disabled = !!c.disabled;
    const navigate = () => {
      const target = destination(action, Number(page), data, item.value);
      draw(target);
      const root = get(client);
      const sameMenu = item.tagName === 'SELECT' && root.querySelector('select[data-action="' + CSS.escape(action) + '"]');
      const next = sameMenu || root.querySelector('[data-action="home"]') || root.querySelector('button:enabled');
      next?.focus({ preventScroll: true });
      root.querySelector('.embed').scrollIntoView({ block: 'nearest' });
      get('notice').textContent = fixtures[target].embeds[0].title + ' · Đang xem dữ liệu mẫu.';
    };
    if (c.type === 2) {
      item.append(escape(c.label));
      item.dataset.style = c.style;
      item.onclick = navigate;
    } else {
      item.setAttribute('aria-label', c.placeholder);
      if (!c.options.some(o => o.default)) {
        const hint = new Option(c.placeholder, '', true, true);
        hint.disabled = true;
        item.add(hint);
      }
      for (const o of c.options) {
        const label = o.description ? o.label + ' · ' + o.description : o.label;
        item.add(new Option(label, o.value, !!o.default, !!o.default));
      }
      item.onchange = navigate;
    }
    return item;
  }

  function draw(key) {
    if (!Object.hasOwn(fixtures, key)) throw new Error('Missing UI fixture: ' + key);
    const payload = fixtures[key];
    state.querySelector('[data-current]')?.remove();
    if (![...state.options].some(o => o.value === key)) {
      const current = new Option(payload.embeds[0].title, key);
      current.dataset.current = '';
      state.add(current);
    }
    state.value = key;
    get('payload').textContent = JSON.stringify(payload, null, 2);
    for (const id of ['desktop', 'mobile']) {
      const head = element('div', 'message-head', 'UmaGP');
      head.append(element('span', 'private', key.startsWith('pvp-') ? 'Hiển thị trong kênh' : 'Chỉ bạn có thể thấy tin này'));
      const root = get(id);
      root.replaceChildren(head, ...payload.embeds.map(embed));
      for (const row of payload.components ?? []) {
        const wrapper = element('div', 'row');
        wrapper.append(...row.components.map(c => control(c, id)));
        root.append(wrapper);
      }
    }
  }
  state.onchange = () => { back = 'collection'; get('notice').textContent = ''; draw(state.value); };
  draw('home');
}

const html = `<!doctype html>
<html lang="vi"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>UmaGP · Xem trước giao diện Discord</title>
<style>
:root{color-scheme:dark;font-family:"Segoe UI",system-ui,sans-serif;color:#f2f3f5;background:#1e1f22;font-size:16px;line-height:1.5}
*{box-sizing:border-box}body{margin:0}main{max-width:1120px;margin:0 auto;padding:32px 24px}
h1{font-size:26px;line-height:1.25;margin:0 0 12px}p{color:#c4c7cc;max-width:72ch;margin:0 0 24px}
.toolbar{margin-bottom:28px}label{display:grid;gap:6px;font-size:14px;color:#d5d7dc;width:fit-content;max-width:100%;grid-template-columns:minmax(0,1fr)}
select,button{font:inherit;color:inherit;border:0;border-radius:4px;min-height:40px;min-width:0;max-width:100%;cursor:pointer}
select{padding:8px 24px 8px 12px;background:#1e1f22;border:1px solid #777d89;text-overflow:ellipsis}
button{padding:8px 14px;background:#4e5058;line-height:1.25;overflow-wrap:anywhere}
button:active{transform:translateY(1px)}:focus-visible{outline:3px solid #00a8fc;outline-offset:3px}
button:disabled{opacity:.58;cursor:default;transform:none}button[data-style="1"]{background:#515ce6}button[data-style="3"]{background:#217743}button[data-style="4"]{background:#bd2e35}
button[data-style="1"],button[data-style="3"],button[data-style="4"]{color:#fff}
@media(hover:hover){button:enabled:hover{filter:brightness(1.06)}select:hover{border-color:#b5bac1}}
.workspace{display:grid;grid-template-columns:minmax(0,1fr) 360px;gap:32px;align-items:start}.workspace section{min-width:0}
.label{font-size:14px;color:#b5bac1;margin-bottom:10px}.client{background:#313338;padding:22px 20px;min-width:0;border-radius:8px}.mobile{padding:18px 12px}
.message-head{font-size:16px;font-weight:600;margin-bottom:12px}.private{font-weight:400;color:#b5bac1;font-size:12px;margin-left:10px}
.embed{background:#2b2d31;border-left:4px solid #60cc3e;border-radius:4px;padding:16px;max-width:520px;overflow-wrap:anywhere;scroll-margin:12px}
.embed h2{font-size:17px;line-height:1.35;margin:0}.description{margin-top:10px;white-space:pre-line;font-size:14px;color:#dbdee1;line-height:1.5}
.fields{display:flex;gap:16px;flex-wrap:wrap;margin-top:16px}.field{flex:1 0 100%;min-width:0;font-size:14px;white-space:pre-line}.field.inline{flex:1 1 120px}
.field strong{display:block;font-size:14px;color:#f2f3f5;margin-bottom:3px}.value{color:#dbdee1}.footer{margin-top:16px;font-size:12px;color:#b5bac1}
.row{display:flex;flex-wrap:wrap;gap:8px;margin-top:8px;max-width:520px}.row button,.row select{font-size:14px}.row select{width:100%}
.mobile .row button{flex:1 1 auto}.mobile .embed{padding:12px}.timestamp{background:#41434a;border-radius:3px;padding:0 3px;font-size:.92em}
.notice{display:block;min-height:24px;margin-top:18px;font-size:14px;color:#c4c7cc}.raw{margin-top:22px;color:#b5bac1;font-size:14px}
summary{cursor:pointer;min-height:44px;padding:10px 0}pre{white-space:pre-wrap;word-break:break-word;max-height:300px;overflow:auto;font-size:12px}
::selection{background:#4b559c;color:white}
@media(max-width:820px){main{padding:24px 16px}.workspace{grid-template-columns:minmax(0,1fr)}.phone-section{max-width:360px}.client{padding:16px 12px}.row button{flex:1 1 auto}.row select,select{font-size:16px}button,select{min-height:44px}}
@media(prefers-reduced-motion:reduce){button:active{transform:none}}
</style></head><body><main>
<h1>Giao diện tương tác UmaGP</h1>
<p>Thử chọn đội hình, nhận lời đua hoặc xem câu trả lời có nguồn. Dữ liệu mẫu được đặt lại khi mở lại bảng. Bản xem trước chạy ngoại tuyến, không gọi Gemini hoặc trừ Carats.</p>
<div class="toolbar"><label for="state">Màn hình và trạng thái<select id="state">
<option value="home">Bảng cá nhân</option><option value="pity">Bảo đảm 3★</option><option value="collection">Bộ sưu tập</option>
<option value="ask-web">Gemini trả lời có nguồn</option><option value="web-search">Kết quả tìm trên web</option><option value="help-web">Hướng dẫn tra cứu</option>
<option value="team-start">Chọn đội hình</option><option value="pvp-active">Lời mời đua</option><option value="pvp-completed">Kết quả đua</option><option value="league-current">Giải tuần</option>
<option value="filter-shards">Mảnh nhân vật</option><option value="filter-upgrade">Đủ mảnh nâng sao</option><option value="runner">Thẻ nhân vật</option>
<option value="raised-runner">Đã nâng sao</option><option value="focus-Speed">Chọn chỉ số Speed</option><option value="trained-Speed">Đã tập Speed</option>
<option value="success">Đã nhận thưởng</option><option value="work">Đã làm việc</option><option value="error">Lỗi và cách xử lý</option>
<option value="cooldowns">Lịch hồi lượt</option><option value="empty">Bộ sưu tập trống</option><option value="help">Trợ giúp bắt đầu</option><option value="help-play">Hồ sơ và trò chơi</option>
</select></label></div>
<div class="workspace"><section aria-label="Máy tính"><div class="label">Khung máy tính</div><div class="client" id="desktop"></div></section><section class="phone-section" aria-label="Điện thoại"><div class="label">Khung điện thoại · tối đa 360 px</div><div class="client mobile" id="mobile"></div></section></div>
<output class="notice" id="notice" aria-live="polite"></output>
<details class="raw"><summary>Dữ liệu Discord của màn hình này</summary><pre id="payload"></pre></details>
</main><script type="application/json" id="fixtures">${data}</script><script>(${preview.toString().replaceAll('\r\n', '\n')})();</script></body></html>\n`;
await writeFile(output, html, 'utf8');
console.log(`UI preview written: ${output}`);
