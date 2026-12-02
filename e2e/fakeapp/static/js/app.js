// The stand-in app's page: the shared shell with two pages, and a third
// reached by its address only.
import { startApp } from '../_ui/js/shell.js';

startApp({
  name: 'fake',
  title: 'Fake',
  tagline: 'a stand-in app for the browser tests',
  pages: [
    { route: 'home', label: 'Home', load: () => import('./pages/home.js') },
    { route: 'other', label: 'Other', load: () => import('./pages/other.js') },
    { route: 'table', label: 'Table', load: () => import('./pages/table.js'), nav: false },
  ],
  defaultRoute: 'home',
});
