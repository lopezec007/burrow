// The stand-in app's page: the shared shell with two pages, and a third
// reached by its address only. /fake/?pages=N#/... adds N more pages to the
// navigation (each shows the second), for the tests of a title bar with more
// in it than fits a line (12-frame.spec.js).
import { startApp } from '../_ui/js/shell.js';

const more = Math.min(20, Number(new URLSearchParams(location.search).get('pages')) || 0);

startApp({
  name: 'fake',
  title: 'Fake',
  tagline: 'a stand-in app for the browser tests',
  pages: [
    { route: 'home', label: 'Home', load: () => import('./pages/home.js') },
    { route: 'other', label: 'Other', load: () => import('./pages/other.js') },
    { route: 'table', label: 'Table', load: () => import('./pages/table.js'), nav: false },
    ...Array.from({ length: more }, (_, i) => ({ route: `more-${i + 1}`, label: `Section ${i + 1}`, load: () => import('./pages/other.js') })),
  ],
  defaultRoute: 'home',
});
