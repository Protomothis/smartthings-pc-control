#!/usr/bin/env node
/*
 * Generate the current device profiles from tools/profile-template.yml (#107).
 *
 *   cd edge && bun tools/gen-profiles.js           # (re)write profiles/*
 *   cd edge && bun tools/gen-profiles.js --check   # exit 1 if any file is stale
 *   cd edge && bun tools/gen-profiles.js --media-component
 *        # #118: the alternative layout - the media group (audioTrackData,
 *        # mediaPlayback, mediaTrackControl, audioVolume, audioMute) moves out
 *        # of main into a component `media`. For packaging a Dev channel build
 *        # to compare the two screens; do not commit its output (the sync test
 *        # fails on purpose), run the plain command again afterwards.
 *
 * `node` works the same. One template, three files: without and with the
 * `battery` component (#116 - a desktop must not carry an empty battery
 * card), and #185's headless Linux server, all in the Switch category (#136).
 * Up to v12 there were twenty, one per `iconStyle` value (#100) - the user
 * picks the icon in the app now.
 *
 *   pc.v21            profiles/pc-v21.yml             no battery
 *   pc-battery.v21    profiles/pc-battery-v21.yml     battery
 *   pc-server.v21     profiles/pc-server-v21.yml      server: no battery, no desktop lines
 *
 * and each again with `-load` (#188): pc-load.v21, pc-battery-load.v21,
 * pc-server-load.v21 - the load card for a PC with telemetry on. #194: the
 * card's optional rows (`CARD_ROWS`: the GPU row, the power row) make each
 * `-load` name four - `-load`, `-load-nogpu`, `-load-nowatt`,
 * `-load-nogpu-nowatt` - for a PC that cannot read them. Fifteen in all:
 * the rows exist only inside the card, so they multiply the three card
 * names, not the six.
 *
 * The rules are deliberately small; `--check` (CI: npm run check-profiles)
 * fails when a file on disk is not what they produce:
 *
 *   1. Normalise line endings to LF and drop the template's header - every
 *      line before the first one that starts with `name:`.
 *   2. Replace `__NAME__` and `__CATEGORY__` (each exactly once; the
 *      category is `CATEGORY`).
 *   3. Keep the lines between `# @battery-begin` and `# @battery-end` only for
 *      a battery profile; drop the two marker lines always.
 *   3a. (#185) Keep the lines between `# @desktop-begin` and `# @desktop-end`
 *      only for a desktop (non-server) profile; drop the marker lines always.
 *      What a headless server cannot do: lock, screen, session, media,
 *      presets, messages, the watch list, keep-awake.
 *   3a'. (#188) Keep the lines between `# @load-begin` and `# @load-end` only
 *      for a load profile; drop the marker lines always.
 *   3a''. (#194) For each of `CARD_ROWS`: keep the lines between
 *      `# @<row>-begin` and `# @<row>-end` unless the profile hides the row
 *      (`-nogpu`, `-nowatt`); drop the marker lines always.
 *   3b. (#118) The lines between `# @media-begin` and `# @media-end` stay where
 *      they are by default; with --media-component they move, under a
 *      `- id: media` component header, to the `# @media-component` line. The
 *      three marker lines are dropped either way.
 *   3c. (#129) Drop every other comment line (`#` after optional spaces): the
 *      template explains itself, the copies do not need to.
 *   4. Prepend the generated header below.
 *
 * `VERSION` and `CATEGORY` are also in src/profiles.lua; the Lua test reads
 * them back out of this file, so the two cannot drift apart without the suite
 * failing.
 */
'use strict';

const fs = require('fs');
const path = require('path');

const EDGE = path.resolve(__dirname, '..');
const TEMPLATE = path.join(EDGE, 'tools', 'profile-template.yml');
const OUT_DIR = path.join(EDGE, 'profiles');

// The profile generation. A screen change bumps this AND the name in
// src/profiles.lua (`profiles.VERSION`); the files of the old generation then
// stay in profiles/ untouched, for the devices that have not moved yet -
// unless that generation was never published (`profiles.UNSHIPPED_VERSIONS`),
// in which case its files are deleted instead.
// 3: pcMessage replaced the standard notification/speechSynthesis pair.
// 4: pcNotify (send only) replaced pcMessage; v2 and v3 were never published.
// 5: pcToast (send + lastMessage, the row's value) replaced pcNotify; v4 was
//    never published either.
// 6: pcApps (a summary row; one child device per watched app, #123) replaced
//    the kind-based pcActivity; v5 was never published either.
// 7: the watch card - component `apps` with pcWatch (summary, names, five
//    slots a routine reads) replaced pcApps and the per-app child devices;
//    v6 was never published either.
// 8: the watch card's preview - the main view shows a component card's first
//    three state rows side by side, so the slots come before `names` and
//    their values are short ("실행 중", not "실행 중 (Running)"); v7 was
//    never published either.
// 9: no screen change - the capability presentation of pcWatch was updated
//    seconds before v8 was packaged, and v8's device presentation was built
//    from the old one; a fresh name regenerates it. v8 was never published
//    either.
// 10: the watch card moved to a new capability id, pcWatchList
//    (`numbersystem53811.pcwatchlist`): v9's device presentation was still
//    built from pcWatch's FIRST presentation, ten minutes after the update -
//    a capability presentation is frozen at first use, like its definition.
//    v9 was never published either.
// 11: #136 - the default style is monitor (SmartMonitor), not others: the
//    Android app offers no "change icon" for an Others device. The bare name
//    now stands for monitor and others gets `pc-others.v11`; up to v10 the
//    bare name was others (profiles.PAST_DEFAULTS).
// 12: #136 again - SmartMonitor has no "change icon" option in the app
//    either; the default is switch (Switch, a category with an icon set).
//    `pc-monitor.v12` and `pc-others.v12` are the two named ones. v11 was
//    never published.
// 13: #136 - the switch default gave the app's own "change icon" option, so
//    the `iconStyle` preference and its eighteen variants are gone: two
//    profiles, Switch. v12 was never published either.
// 14-16: edge-v1.3.0 Dev builds, rolled back (profiles.ROLLBACK).
// 17: #188 - the load card (component `load`: pcCpuLoad, pcGpuLoad,
//    pcPowerDraw) and a `-load` twin of every name; v13 stays packaged.
// 18: #194 - the load card gains a trend row per value (pcCpuTrend,
//    pcGpuTrend, pcPowerTrend) and the standard powerMeter; v17 lived on the
//    Dev channel only (edge-v1.3.0 rc).
// 19: #194 - the trend rows go again (the sparklines looked out of place in
//    the app); the load card is the three values and powerMeter. v18 lived
//    on the Dev channel only. `pollInterval` gains 15 s, its new default.
//    #194 later: three more names, the load card without its power rows
//    (`-nowatt`), still v19 (new names, the six unchanged).
// 20: #194 - the power row is powerMeter alone (pcPowerDraw said the same in
//    text beside it), which changes the card names' capability lists; and a
//    `-nogpu` card for a PC without a GPU reading. v17-v19 lived on the Dev
//    channel only.
// 21: #199 - the load card gains the memory row (pcMemLoad) second: CPU ·
//    메모리 · GPU · 전력, so the main screen's preview reads CPU · 메모리 ·
//    GPU. v20 was published (edge 1.3.0) and its fifteen files stay.
const VERSION = 21;

const CATEGORY = 'Switch';

// #194: the load card's optional rows, in name order - the template marker
// (`# @<marker>-begin`) and the name suffix of a card without the row. The
// same list as `profiles.CARD_ROWS` in src/profiles.lua.
const CARD_ROWS = [
  { key: 'gpu', marker: 'gpu', suffix: '-nogpu' },
  { key: 'watts', marker: 'power', suffix: '-nowatt' },
];

// Every subset of CARD_ROWS to hide, the empty one (the full card) first.
function hiddenSets() {
  let sets = [{}];
  for (const row of CARD_ROWS) {
    sets = sets.concat(sets.map((set) => ({ ...set, [row.key]: true })));
  }
  return sets;
}

// The profiles this template makes. #185: `server` drops the desktop lines.
// A server battery twin would be `{ battery: true, server: true }`. #188:
// `load` keeps the load card. #194: `hide` drops card rows - only with
// `load`.
const VARIANTS = [];
for (const [load, hide] of [[false, {}], ...hiddenSets().map((set) => [true, set])]) {
  VARIANTS.push({ battery: false, server: false, load, hide });
  VARIANTS.push({ battery: true, server: false, load, hide });
  VARIANTS.push({ battery: false, server: true, load, hide });
}

function profileName({ battery, server, load, hide }) {
  let name = 'pc' + (server ? '-server' : '') + (battery ? '-battery' : '');
  if (load) {
    name += '-load';
    for (const row of CARD_ROWS) {
      if (hide[row.key]) name += row.suffix;
    }
  }
  return name + '.v' + VERSION;
}

// pc.v3 -> pc-v3.yml, pc-tv-battery.v3 -> pc-tv-battery-v3.yml
function fileName(name) {
  return name.replace(/\.v(\d+)$/, '-v$1') + '.yml';
}

function header({ battery, server, load, hide }, mediaComponent) {
  const hidden = CARD_ROWS.filter((row) => hide[row.key]).map((row) => 'no ' + row.marker + ' row');
  const lines = [
    '# GENERATED by tools/gen-profiles.js from tools/profile-template.yml - do not edit.',
    '# battery component: ' + (battery ? 'yes' : 'no')
      + ' · load component: ' + (load ? ['yes', ...hidden].join(', ') : 'no')
      + ' · media group: ' + (server ? 'none' : mediaComponent ? 'component media' : 'main'),
  ];
  if (server) lines.push('# server (#185): the @desktop lines are left out');
  return lines.join('\n') + '\n';
}

// #118: the component the media group becomes with --media-component.
const MEDIA_COMPONENT = ['  - id: media', '    label: 미디어', '    capabilities:'];

function replaceOnce(text, placeholder, value) {
  const parts = text.split(placeholder);
  if (parts.length !== 2) {
    throw new Error('the template must contain ' + placeholder + ' exactly once, found ' + (parts.length - 1));
  }
  return parts.join(value);
}

function render(template, variant, mediaComponent) {
  const { battery, server, load, hide } = variant;
  const lines = template.replace(/\r\n/g, '\n').split('\n');
  const first = lines.findIndex((line) => line.startsWith('name:'));
  if (first < 0) throw new Error('the template has no `name:` line');

  const out = [];
  const media = [];
  let inBattery = false;
  let inMedia = false;
  let inDesktop = false;
  let inLoad = false;
  // #194: the open card-row block, if any (`CARD_ROWS`).
  let inRow = null;
  let mediaAt = -1;
  for (const line of lines.slice(first)) {
    if (line === '# @battery-begin') {
      inBattery = true;
    } else if (line === '# @battery-end') {
      inBattery = false;
    } else if (line === '# @desktop-begin') {
      if (inDesktop) throw new Error('nested # @desktop-begin');
      inDesktop = true;
    } else if (line === '# @desktop-end') {
      inDesktop = false;
    } else if (line === '# @load-begin') {
      inLoad = true;
    } else if (line === '# @load-end') {
      inLoad = false;
    } else if (CARD_ROWS.some((row) => line === '# @' + row.marker + '-begin')) {
      if (inRow) throw new Error('nested card-row block in # @' + inRow.marker);
      inRow = CARD_ROWS.find((row) => line === '# @' + row.marker + '-begin');
    } else if (inRow && line === '# @' + inRow.marker + '-end') {
      inRow = null;
    } else if (line === '# @media-begin') {
      inMedia = true;
    } else if (line === '# @media-end') {
      inMedia = false;
    } else if (line === '# @media-component') {
      mediaAt = out.length;
    } else if (/^\s*#/.test(line)) {
      // a template comment
    } else if (inBattery && !battery) {
      // not a battery profile
    } else if (inLoad && !load) {
      // not a load profile
    } else if (inRow && hide[inRow.key]) {
      // #194: a card without this row
    } else if (inDesktop && server) {
      // not on a server
    } else if (inMedia && mediaComponent) {
      media.push(line);
    } else {
      out.push(line);
    }
  }
  if (inBattery) throw new Error('# @battery-begin without # @battery-end');
  if (inMedia) throw new Error('# @media-begin without # @media-end');
  if (inDesktop) throw new Error('# @desktop-begin without # @desktop-end');
  if (inLoad) throw new Error('# @load-begin without # @load-end');
  if (inRow) throw new Error('# @' + inRow.marker + '-begin without its end');
  if (mediaComponent && media.length > 0) {
    if (mediaAt < 0) throw new Error('the template has no # @media-component line');
    out.splice(mediaAt, 0, ...MEDIA_COMPONENT, ...media);
  }

  let body = out.join('\n');
  body = replaceOnce(body, '__NAME__', profileName(variant));
  body = replaceOnce(body, '__CATEGORY__', CATEGORY);
  return header(variant, mediaComponent) + body;
}

function main() {
  const check = process.argv.includes('--check');
  // #118: the alternative layout, for a Dev channel comparison only. The
  // committed files are the default (media group in main), which is what
  // --check holds them to (tests/profilegen_test.lua checks the layout rules).
  const mediaComponent = process.argv.includes('--media-component');
  if (check && mediaComponent) {
    process.stderr.write('--check verifies the committed (default) layout; drop --media-component\n');
    process.exit(2);
  }
  const template = fs.readFileSync(TEMPLATE, 'utf8');
  const stale = [];
  let written = 0;

  for (const variant of VARIANTS) {
    const file = path.join(OUT_DIR, fileName(profileName(variant)));
    const text = render(template, variant, mediaComponent);
    let current = null;
    try {
      current = fs.readFileSync(file, 'utf8').replace(/\r\n/g, '\n');
    } catch (e) {
      current = null;
    }
    if (current === text) continue;
    if (check) {
      stale.push(path.relative(EDGE, file));
    } else {
      fs.writeFileSync(file, text);
      written++;
    }
  }

  if (check) {
    if (stale.length > 0) {
      process.stderr.write('stale generated profiles (run `bun tools/gen-profiles.js`):\n  ' + stale.join('\n  ') + '\n');
      process.exit(1);
    }
    process.stdout.write('profiles are in sync with tools/profile-template.yml\n');
    return;
  }
  process.stdout.write('wrote ' + written + ' of ' + VARIANTS.length + ' profiles'
    + (mediaComponent ? ' with the media group in component `media` - do not commit these' : '') + '\n');
}

main();
