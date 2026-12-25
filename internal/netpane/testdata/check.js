// node internal/netpane/testdata/check.js — net.js's pure helpers.
'use strict';
const { rate, fmt, unquote } = require('../net.js');
let bad = 0;
const eq = (got, want, what) => { if (got !== want) { bad++; console.error(`${what}: got ${got}, want ${want}`); } };
eq(rate(0, 0, 1250000, 1000), 10, '1.25 MB in 1 s is 10 Mbit/s');
eq(rate(0, 0, 125000, 500), 2, '125 kB in 0.5 s');
eq(rate(5, 1000, 5, 1000), 0, 'no time passed');
eq(fmt(12.345), '12 Mbit/s', 'fast rates round');
eq(fmt(1.6), '1.60 Mbit/s', 'slow rates keep two places');
eq(unquote('"1 1000 86 934274"'), '1 1000 86 934274', 'hub-quoted meter data');
eq(unquote('5'), '5', 'unquoted data passes through');
if (bad) process.exit(1);
console.log('net.js checks ok');
