// Reference data: an app's small "enum" tables (categories, statuses,
// accounts...) loaded once and kept current as pages create, change and
// delete rows. Every app had its own copy of this; an app's state.js now
// makes one and adds its own lookups beside it.
//
//   export const data = makeRefData({
//     tables: ['items', 'statuses'],
//     load: () => api.ref(),                              -> {items: [...], statuses: [...]}
//     create: (table, body) => api.createRef(table, body),      -> the new row
//     update: (table, id, body) => api.updateRef(table, id, body),   -> the saved row
//     remove: (table, id) => api.deleteRef(table, id),
//   });
//   export const { ref, saveRef, removeRef, onRefChange } = data;
//
//   ref.items                   -> array of rows (as the API returns them)
//   ref.by.items.get(id)        -> one row
//   await data.load()           (re)load every table; listeners are told '*'
//   await saveRef('items', null, {name: 'Comb'})    -> create
//   await saveRef('statuses', 3, {color: '#d62828'}) -> update
//   await removeRef('statuses', 4)
//   onRefChange((table) => {...})   told after any of the above; returns a function that stops it
//   data.set('statuses', rows)      replace one table (an endpoint returned it whole)
//   data.nameOf('items', id)        a row's name, or ''
//   data.sorted('items', 'name')    a sorted copy
//   data.store                      what refedit.js wants: configureRefTables({store: data.store})

import { byText } from './util.js';

export function makeRefData({ tables, load, create, update, remove }) {
  const ref = { by: {} };
  for (const t of tables) { ref[t] = []; ref.by[t] = new Map(); }

  const index = (table) => { ref.by[table] = new Map(ref[table].map((r) => [r.id, r])); };

  const listeners = new Set();
  function onRefChange(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
  }
  function changed(table) {
    for (const fn of listeners) { try { fn(table); } catch (e) { console.error(e); } }
  }

  /** Fill every table from what `load` returns (or from `all`, already fetched). */
  async function loadAll(all = null) {
    const data = all || await load();
    for (const t of tables) { ref[t] = data[t] || []; index(t); }
    changed('*');
  }

  /** Create (id == null) or update a row; the cache follows. Returns the saved row. */
  async function saveRef(table, id, body) {
    const row = id == null ? await create(table, body) : await update(table, id, body);
    const i = ref[table].findIndex((r) => r.id === row.id);
    if (i >= 0) ref[table][i] = row; else ref[table].push(row);
    index(table);
    changed(table);
    return row;
  }

  /** Delete a row (rejects with the server's message while it is in use). */
  async function removeRef(table, id) {
    await remove(table, id);
    ref[table] = ref[table].filter((r) => r.id !== id);
    index(table);
    changed(table);
  }

  function set(table, rows) {
    ref[table] = rows || [];
    index(table);
    changed(table);
  }

  return {
    ref,
    load: loadAll,
    saveRef,
    removeRef,
    onRefChange,
    set,
    nameOf: (table, id) => (id == null ? '' : ref.by[table].get(id)?.name ?? ''),
    sorted: (table, key = 'name') => [...ref[table]].sort((a, b) => byText(a[key], b[key])),
    store: {
      rows: (table) => ref[table],
      get: (table, id) => ref.by[table].get(id),
      save: saveRef,
      remove: removeRef,
    },
  };
}
