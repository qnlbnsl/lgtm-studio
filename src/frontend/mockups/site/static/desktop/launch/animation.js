// The font supplies the outlines. The paths only set the order in which ink appears.
const markWeight = 650;
const glyphs = [
  {
    char: 'L',
    ms: 305,
    path: [
      [34, 13],
      [34, 80],
      [75, 80],
    ],
  },
  {
    char: 'G',
    ms: 445,
    path: [
      [77, 32],
      [69, 21],
      [55, 17],
      [40, 19],
      [27, 29],
      [23, 47],
      [26, 65],
      [35, 77],
      [51, 82],
      [66, 77],
      [76, 65],
      [76, 54],
      [51, 54],
    ],
  },
  { char: 'T', ms: 310, path: [[20, 18], [80, 18], null, [50, 18], [50, 86]] },
  {
    char: 'M',
    ms: 520,
    path: [
      [17, 86],
      [17, 14],
      [50, 79],
      [83, 14],
      [83, 86],
    ],
  },
];
const drawEnd = glyphs.reduce((end, letter) => end + letter.ms, 0);
const foldSpeed = 2.6;
const foldAt = drawEnd + 110,
  foldTime = 1360 / foldSpeed,
  endTime = foldAt + foldTime + 260;
// Let the M clear the S before the title fades in over the last part of the fold.
const titleTime = foldTime * 0.18 + 260;
const reduced = matchMedia('(prefers-reduced-motion: reduce)');
const clamp = (x) => Math.max(0, Math.min(1, x));
const ease = (t) => t * t * (3 - 2 * t);
const mix = (a, b, t) => a + (b - a) * t;

function inkMap(path, pixels) {
  // Project each painted pixel onto the nearest pen segment once, before playback.
  const segments = [];
  let length = 0;
  for (let i = 1; i < path.length; i++) {
    if (!path[i] || !path[i - 1]) continue;
    const [x, y] = path[i - 1],
      dx = path[i][0] - x,
      dy = path[i][1] - y;
    const size = Math.hypot(dx, dy);
    segments.push({ x, y, dx, dy, size, start: length });
    length += size;
  }
  const offsets = [],
    times = [],
    coverage = [];
  for (let k = 3; k < pixels.data.length; k += 4) {
    if (!pixels.data[k]) continue;
    const index = k >> 2;
    const x = (((index % pixels.width) + 0.5) * 120) / pixels.width - 10;
    const y = ((Math.floor(index / pixels.width) + 0.5) * 120) / pixels.width - 10;
    let best = Infinity,
      distance = 0;
    for (const line of segments) {
      const a = x - line.x,
        b = y - line.y;
      const t = clamp((a * line.dx + b * line.dy) / (line.size * line.size));
      const d = (a - t * line.dx) ** 2 + (b - t * line.dy) ** 2;
      if (d < best) {
        best = d;
        distance = line.start + t * line.size;
      }
    }
    offsets.push(k);
    times.push(distance / length);
    coverage.push(pixels.data[k]);
  }
  return { offsets, times, coverage };
}

function makeLetter(letter, font, color, resolution) {
  const image = document.createElement('canvas');
  image.width = image.height = resolution;
  const ctx = image.getContext('2d', { willReadFrequently: true });
  ctx.fillStyle = color;
  ctx.font = font;
  ctx.textAlign = 'center';
  ctx.fillText(letter.char, resolution / 2, resolution * 0.8);
  const pixels = ctx.getImageData(0, 0, resolution, resolution);
  const { offsets, times, coverage } = inkMap(letter.path, pixels);
  let last = 1;
  function reveal(progress) {
    if (progress === last) return;
    last = progress;
    // A short feather keeps the pen from advancing in hard, separated slices.
    const front = progress * 1.095;
    for (let i = 0; i < offsets.length; i++) {
      pixels.data[offsets[i]] = coverage[i] * ease(clamp((front - times[i]) / 0.095));
    }
    ctx.putImageData(pixels, 0, 0);
  }
  return { image, reveal };
}

// Keep size, position and the title on one clock. Only the active stroke changes pixels.
function paint(layout, ms) {
  const { canvas, ctx, unit, letters, name, offset, row, columns, stackScale, stackY, titleX } = layout;
  const fold = clamp((ms - foldAt) / foldTime);
  ctx.clearRect(0, 0, canvas.width, canvas.height);
  let start = 0;
  const samples = fold > 0 && fold < 1 ? 4 : 1;
  ctx.globalCompositeOperation = samples > 1 ? 'lighter' : 'source-over';
  ctx.globalAlpha = 1 / samples;
  for (const [i, letter] of letters.entries()) {
    const draw = clamp((ms - start) / glyphs[i].ms);
    start += glyphs[i].ms;
    if (!draw) break;
    letter.reveal(mix(draw, ease(draw), 0.36));
    // Average a short exposure during the fold to soften motion between display frames.
    for (let j = 0; j < samples; j++) {
      const t = clamp(fold + ((j - (samples - 1) / 2) * 3.5) / foldTime);
      const x = mix(row[i], columns[i % 2] * stackScale - offset, ease(t));
      const y = (stackY + (i < 2 ? -0.3 : 0.3) * stackScale) * ease(clamp(t / 0.58));
      const side = unit * 1.2 * mix(2.52, 0.7 * stackScale, ease(clamp(t / 0.55)));
      ctx.drawImage(
        letter.image,
        canvas.width / 2 + x * unit - side / 2,
        canvas.height / 2 + y * unit - side / 2,
        side,
        side,
      );
    }
  }
  const title = ease(clamp((ms - (endTime - titleTime)) / titleTime));
  name.style.opacity = title;
  name.style.transform = 'translate(' + (titleX + 0.16 * (1 - title)) + 'em,-50%)';
}

function drawWaves() {
  const paths = Array.from(
    { length: 28 },
    (_, i) =>
      `<path opacity="${0.17 + i * 0.012}" d="M-10 ${292 + i * 12} C155 ${38 + i * 12} 267 ${814 - i * 16} 405 450"/>`,
  ).join('');
  function ribbon(id, start, end, transform) {
    return `<svg viewBox="0 0 432 900" preserveAspectRatio="none" fill="none">
      <defs><linearGradient id="${id}">
        <stop stop-color="var(--${start})"/>
        <stop offset=".5" stop-color="var(--accent)"/>
        <stop offset="1" stop-color="var(--${end})"/>
      </linearGradient></defs>
      <g stroke="url(#${id})" transform="${transform}">${paths}</g>
    </svg>`;
  }
  const waves = document.querySelector('.waves');
  waves.innerHTML =
    ribbon('left', 'success', 'primary', '') + ribbon('right', 'primary', 'success', 'rotate(180 216 450)');
  return waves.getAnimations({ subtree: true });
}

async function prepare() {
  const canvas = /** @type {HTMLCanvasElement} */ (document.querySelector('.mark'));
  const name = /** @type {HTMLElement} */ (document.querySelector('.name'));
  const style = getComputedStyle(name);
  const face = style.fontFamily;
  await Promise.allSettled([
    document.fonts.load(style.fontWeight + ' 100px ' + face, 'Studio'),
    document.fonts.load(markWeight + ' 100px ' + face, 'LGTM'),
  ]);
  const em = parseFloat(style.fontSize);
  const unit = em * Math.max(2, devicePixelRatio);
  canvas.width = Math.round(8.6 * unit);
  canvas.height = Math.round(2.4 * unit);
  const resolution = Math.ceil(3.024 * unit);
  const font = markWeight + ' ' + resolution / 1.2 + 'px ' + face;
  const color = getComputedStyle(canvas).color;
  const letters = glyphs.map((g) => makeLetter(g, font, color, resolution));
  // Align the two rows with the ink of the S, including its overshoot below the baseline.
  const ctx = canvas.getContext('2d');
  ctx.imageSmoothingQuality = 'medium';
  ctx.font = style.fontWeight + ' ' + em + 'px ' + face;
  const s = ctx.measureText('S');
  const capHeight = (s.actualBoundingBoxAscent + s.actualBoundingBoxDescent) / em;
  const baseline = /** @type {HTMLElement} */ (name.querySelector('.baseline')).offsetTop - name.offsetHeight / 2;
  const stackScale = capHeight / (0.6 + 0.7 * capHeight);
  const stackY = (baseline + s.actualBoundingBoxDescent) / em - (0.3 + 0.36 * 0.7) * stackScale;
  const gap = 0.25;
  return {
    letters,
    unit,
    canvas,
    name,
    ctx,
    stackScale,
    stackY,
    offset: (name.offsetWidth / em + gap) / 2,
    titleX: (stackScale + gap - name.offsetWidth / em) / 2,
    row: [-2.85, -1.19, 0.53, 2.41],
    columns: [-0.29, 0.23],
  };
}

async function play() {
  const layout = await prepare();
  const waves = drawWaves();
  const duration = Math.max(endTime, ...waves.map((wave) => Number(wave.effect.getComputedTiming().endTime)));
  // Stand-in state timing: ready opens at the animation endpoint for a reproducible saved state.
  if (document.body.dataset.state === 'ready') {
    paint(layout, duration);
    for (const wave of waves) wave.currentTime = duration;
    // The preload installs its listeners at DOMContentLoaded; wait for them before dispatch.
    if (document.readyState !== 'complete') {
      await new Promise(resolve => window.addEventListener('load', resolve, { once: true }));
    }
    window.dispatchEvent(new Event('mark-visible'));
    window.dispatchEvent(new Event('launch-complete'));
    return;
  }
  let previous;
  let elapsed = 0;
  function tick(now) {
    const drawing = elapsed < endTime;
    elapsed += previous === undefined ? 0 : Math.min(24, now - previous);
    previous = now;
    if (reduced.matches) elapsed = duration;
    for (const wave of waves) wave.currentTime = elapsed;
    if (drawing) {
      paint(layout, elapsed);
      if (elapsed >= endTime) window.dispatchEvent(new Event('mark-visible'));
    }
    if (elapsed < duration) requestAnimationFrame(tick);
    else window.dispatchEvent(new Event('launch-complete'));
  }
  requestAnimationFrame(tick);
}

play();
