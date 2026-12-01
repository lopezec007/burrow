// Password strength: a rough, in-house estimate shown while a password is
// chosen (login.js, the Account page). It is advice only: any password that
// is not empty is accepted.
//
//   strength(pw)          {score: 0..4, label, bits}
//   strengthMeter(input)  an element under `input` that follows what is typed
//
// The estimate is the password's length times the bits per character of the
// kinds of character it uses, less what makes it guessable: one of the most
// common passwords, a run of one character, a keyboard or alphabet sequence,
// a word followed by digits, a date or year.

const COMMON = new Set(`password passw0rd p@ssword p@ssw0rd 123456 1234567 12345678 123456789 1234567890 12345 1234 qwerty qwertyuiop
  abc123 111111 000000 123123 654321 iloveyou admin welcome monkey dragon letmein football baseball sunshine princess
  master shadow superman trustno1 hello login starwars whatever freedom secret squirrel packrat burrow money finance changeme`.split(/\s+/));

const SEQUENCES = ['abcdefghijklmnopqrstuvwxyz', '0123456789', 'qwertyuiop', 'asdfghjkl', 'zxcvbnm', '1qaz2wsx3edc'];

/** How many characters of `s` are part of a run of at least 3 along a sequence (either direction). */
function sequenceChars(s) {
  const lower = s.toLowerCase();
  let count = 0;
  let run = 1;
  for (let i = 1; i <= lower.length; i++) {
    const a = lower[i - 1], b = lower[i];
    const step = b != null && SEQUENCES.some((q) => {
      const j = q.indexOf(a);
      return j >= 0 && (q[j + 1] === b || q[j - 1] === b);
    });
    if (step) { run++; continue; }
    if (run >= 3) count += run;
    run = 1;
  }
  return count;
}

const LABELS = ['Very weak', 'Weak', 'Fair', 'Strong', 'Very strong'];

/** The estimate for one password: score 0 (very weak) to 4 (very strong). */
export function strength(pw) {
  const s = String(pw ?? '');
  if (!s) return { score: 0, label: '', bits: 0 };
  const chars = [...s];
  let pool = 0;
  if (/[a-z]/.test(s)) pool += 26;
  if (/[A-Z]/.test(s)) pool += 26;
  if (/[0-9]/.test(s)) pool += 10;
  if (/[\x20-\x2f\x3a-\x40\x5b-\x60\x7b-\x7e]/.test(s)) pool += 33;
  if (/[^\x00-\x7e]/.test(s)) pool += 100;
  const per = Math.log2(Math.max(pool, 2));

  // Characters that add little: repeats of the one before, and sequence runs.
  let weak = 0;
  for (let i = 1; i < chars.length; i++) if (chars[i] === chars[i - 1]) weak++;
  weak = Math.min(chars.length - 1, weak + sequenceChars(s));
  const distinct = new Set(chars).size;
  let bits = (chars.length - weak) * per + weak * 1;
  if (distinct <= 2) bits = Math.min(bits, 8);

  const bare = s.toLowerCase().replace(/[^a-z0-9@]/g, '');
  if (COMMON.has(s.toLowerCase()) || COMMON.has(bare)) bits = Math.min(bits, 5);
  // A word with digits or a symbol tacked on ("Summer2026!") is the first thing guessed.
  if (/^[A-Za-z]+[0-9]{1,4}[^A-Za-z0-9]?$/.test(s)) bits = Math.min(bits, 30);
  if (/^[0-9]+$/.test(s)) bits = Math.min(bits, chars.length * 3.32);
  if (/(19|20)\d\d/.test(s)) bits -= 6;

  bits = Math.max(0, Math.round(bits));
  const score = bits < 28 ? 0 : bits < 40 ? 1 : bits < 60 ? 2 : bits < 80 ? 3 : 4;
  return { score, label: LABELS[score], bits };
}

/**
 * A strength bar and its label for a password box, updated as it is typed.
 * Returns the element to put under the box.
 */
export function strengthMeter(input) {
  const bars = [0, 1, 2, 3].map(() => document.createElement('span'));
  const bar = document.createElement('span');
  bar.className = 'pw-bar';
  bar.append(...bars);
  const label = document.createElement('span');
  label.className = 'pw-label';
  const meter = document.createElement('div');
  meter.className = 'pw-meter';
  meter.setAttribute('aria-live', 'polite');
  meter.append(bar, label);
  function update() {
    const { score, label: text, bits } = strength(input.value);
    meter.dataset.score = input.value ? String(score) : '';
    bars.forEach((b, i) => b.classList.toggle('on', !!input.value && i < Math.max(1, score)));
    label.textContent = input.value ? text : 'Any password will do; longer is stronger.';
    meter.title = input.value ? `About ${bits} bits by a rough estimate. Any password is accepted.` : '';
  }
  input.addEventListener('input', update);
  update();
  return meter;
}
