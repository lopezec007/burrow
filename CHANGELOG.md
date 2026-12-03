# Changelog

What each release of Burrow changed and fixed, newest first. The Updates
page shows the entries between what runs and the newest release when it
offers an update; docs/design.md ("Release notes") has the format, which
every app's CHANGELOG.md follows too.

## 0.5.0 (2026-12-02)

### Changed
- Updates shows what an update brings before you install it: in the Install and Update all confirmations, and behind a row's "What's new".
- After an install, a row's "What changed" shows what that update brought, until the next one.
- The notes come from each release's entry in the component's CHANGELOG.md, or else its release commit's summary, and the page says which.
- Burrow keeps a CHANGELOG.md of its own.

## 0.4.1 (2026-12-02)

### Fixed
- Checkboxes and radio buttons show a ring when reached with the keyboard, in the portal and every app.

## 0.4.0 (2026-12-02)

### Changed
- Updates has an "Update all" button: one password confirmation installs every component that has a newer release, Burrow first.
- Update all checks for new releases first when what the page knows is old, and lists what that check found.
- Each row shows its own progress, the page carries on while Burrow restarts, and one component failing does not stop the others.

### Fixed
- An update stopped part-way (a reboot) now shows as failed instead of "installing" for ever.

## 0.3.0 (2026-12-02)

### Changed
- Updates compares versions by number, and offers Install only for a release newer than what runs.
- Updates checks again by itself when what it knows is old.

### Fixed
- After an install by hand (git pull and deploy/install.sh), Updates no longer offers to "install" the release already running.
- Table header bands keep their top border on zoomed or scaled displays.

## 0.2.1 (2026-12-01)

### Fixed
- The version shown is always the release tag, even when the same commit carries another kind of tag.

## 0.2.0 (2026-12-01)

### Changed
- Packrat and Planner can move in: Planner on Burrow's PostgreSQL, its users Burrow's.
- The installers are rehearsed as root in a throwaway sandbox before they reach a server.

### Fixed
- The strip under the title bar no longer hides the top edge of the first row of launcher tiles.
- An update of a checkout owned by root can now be built.
