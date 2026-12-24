// An import chain: main.js → lib/greet.js → lib/words.js. Each module is a
// separate request that the preview adds to this page's loaded set.
import { greet } from './lib/greet.js';

const out = document.getElementById('out');
out.textContent = greet('sumi');
document.body.dataset.modules = 'ok';
