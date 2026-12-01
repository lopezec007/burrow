// Says who the portal says is here, and what it passed on.
import { el } from '../../_ui/js/util.js';
import { makeReq } from '../../_ui/js/api.js';

const req = makeReq('Fake');

export async function mount(ctx) {
  const who = await req('GET', 'api/whoami');
  ctx.main.append(
    el('h1', { id: 'hello' }, `Hello, ${ctx.user.name}`),
    el('pre', { id: 'whoami' }, JSON.stringify(who, null, 2)),
    el('button', { id: 'btn-call', onClick: () => req('GET', 'api/whoami').catch(() => {}) }, 'Call the API'));
}
