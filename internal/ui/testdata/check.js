// check.js — unit checks for sumi.js's pure helpers; run by scripts/smoke.sh when node is on PATH.
'use strict';
const { lineDiff, indentLines, sortEntries, join, dirOf, unquote, previewURL, pv } = require('../sumi.js');
let failed = 0;
const eq = (got, want, what) => {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    console.error('FAIL', what, JSON.stringify(got), '!=', JSON.stringify(want));
    failed++;
  }
};
eq(lineDiff(['a', 'b', 'c'], ['a', 'b', 'c']), '', 'no change');
eq(lineDiff(['a', 'b', 'c'], ['a', 'x', 'c']), '@@ line 2\n- b\n+ x', 'one line changed');
eq(lineDiff(['a'], ['a', 'b']), '@@ line 2\n+ b', 'append');
eq(lineDiff(['a', 'b'], ['b']), '- a', 'delete the first line');
eq(lineDiff(['x'], ['y', 'z']), '- x\n+ y\n+ z', 'removals before additions');
let r = indentLines('ab\ncd\nef', 0, 4, false);
eq([r.text, r.s, r.e], ['\tab\n\tcd\nef', 0, 7], 'indent two lines');
eq(indentLines('\tab\n    cd\nef', 1, 6, true).text, 'ab\ncd\nef', 'outdent a tab and four spaces');
eq(indentLines('ab\ncd\n', 0, 3, false).text, '\tab\ncd\n', 'a selection ending at a line start');
eq(indentLines('ab\ncd', 4, 4, true).text, 'ab\ncd', 'outdent with nothing to remove');
eq(sortEntries([{ name: 'b', type: 'f' }, { name: 'z', type: 'd' }, { name: 'a', type: 'f' }]).map((e) => e.name), ['z', 'a', 'b'], 'directories first');
eq([join('.', 'a'), join('x', 'a'), dirOf('a'), dirOf('x/y/a')], ['a', 'x/a', '.', 'x/y'], 'paths');
eq([unquote('a/b.md'), unquote('"has space.md"'), unquote('"new\\nline"'), unquote('"bad\\x01"')], ['a/b.md', 'has space.md', 'new\nline', '"bad\\x01"'], 'event paths');
pv.origin = 'http://127.0.0.1:9';
eq([previewURL('d/a b.md', 's1'), previewURL('x.html', 's1'), previewURL('a.md')],
  ['http://127.0.0.1:9/d/a%20b.md?render&_sumi=s1', 'http://127.0.0.1:9/x.html?_sumi=s1', 'http://127.0.0.1:9/a.md?render'], 'preview URLs');
eq([previewURL('site/index.html', 's1'), previewURL('index.html'), previewURL('myindex.html')],
  ['http://127.0.0.1:9/site/?_sumi=s1', 'http://127.0.0.1:9/', 'http://127.0.0.1:9/myindex.html'], 'index.html framed as its directory');
pv.console = true;
eq([previewURL('x.html', 's1'), previewURL('a.md', 's1'), previewURL('x.html')],
  ['http://127.0.0.1:9/x.html?_sumi=s1&sumi-console', 'http://127.0.0.1:9/a.md?render&_sumi=s1', 'http://127.0.0.1:9/x.html'], 'console bridge only on HTML pages in the frame');
console.log(failed ? failed + ' check(s) failed' : 'sumi.js checks ok');
process.exitCode = failed ? 1 : 0;
