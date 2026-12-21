// Moved from experiments/compare-local.mjs (written in an earlier experiment on this branch; the algorithm and limits are unchanged).
// Diagnostic only: its flags never decide pass or fail in check.mjs.
// Experimental, independent visual check for equally framed RGBA8 images.
// Inspired by Wang et al. (2004), https://ece.uwaterloo.ca/~z70wang/publications/ssim.pdf
// The local contrast/structure term is evaluated after smoothing, alongside a
// colour check. The score is a local diagnostic, not a probability or an approval.
// Supply the actual backdrop for transparent layers. A dimension mismatch
// requires explicit bounds from the capture, never a silent crop.
const limits = { structureLoss: 0.22, rms: 4, meanChannel: 15 };

// Composite before a separable [1, 2, 1] blur to damp small edge differences.
function smooth({ w, h, data }, matte) {
  const pixels = new Float32Array(w * h * 3);
  const row = new Float32Array(w * 3);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const i = (y * w + x) * 4,
        alpha = data[i + 3] / 255;
      for (let c = 0; c < 3; c++) row[3 * x + c] = matte[c] + alpha * (data[i + c] - matte[c]);
    }
    for (let j = 0; j < w * 3; j++) {
      pixels[y * w * 3 + j] = (row[j < 3 ? j : j - 3] + 2 * row[j] + row[j + 3 >= w * 3 ? j : j + 3]) / 4;
    }
  }
  for (let y = 0; y < h; y++) {
    for (let j = 0; j < w * 3; j++) {
      const i = y * w * 3 + j,
        current = pixels[i];
      pixels[i] = ((y ? row[j] : current) + 2 * current + (y + 1 === h ? current : pixels[i + w * 3])) / 4;
      row[j] = current;
    }
  }
  return pixels;
}

export function compareLocal(expected, actual, { matte = [255, 255, 255], onRegion } = {}) {
  if (matte?.length !== 3 || !Array.from(matte).every((v) => Number.isFinite(v) && v >= 0 && v <= 255))
    throw new Error('Expected a three-channel matte');
  for (const { w, h, data } of [expected, actual]) {
    if (
      !Number.isSafeInteger(w) ||
      !Number.isSafeInteger(h) ||
      w < 1 ||
      h < 1 ||
      !(data instanceof Uint8Array || data instanceof Uint8ClampedArray) ||
      data.length !== w * h * 4
    )
      throw new Error('Expected a nonempty RGBA8 image');
  }
  const { w, h } = expected;
  if (w !== actual.w || h !== actual.h)
    return { review: true, reason: 'dimensions', expected: [w, h], actual: [actual.w, actual.h] };
  const a = smooth(expected, matte),
    b = smooth(actual, matte);
  const width = Math.min(8, w),
    height = Math.min(8, h),
    n = width * height;
  // Test whole patches to tolerate subpixel rasterization at a fixed scale.
  // Both directions must find a match. Never discard the edge of the canvas.
  function distance(left, right, x, y, bx, by) {
    let error = 0,
      variance = 0,
      bias = 0,
      maxMean = 0;
    for (let c = 0; c < 3; c++) {
      let sumA = 0,
        sumB = 0,
        power = 0;
      for (let dy = 0; dy < height; dy++) {
        let k = 3 * ((y + dy) * w + x) + c;
        for (let dx = 0; dx < width; dx++, k += 3) {
          const u = left[k],
            v = right[k + 3 * ((by - y) * w + bx - x)];
          sumA += u;
          sumB += v;
          power += u * u + v * v;
          error += (u - v) ** 2;
        }
      }
      variance += power - (sumA * sumA + sumB * sumB) / n;
      bias += (sumA - sumB) ** 2 / n;
      maxMean = Math.max(maxMean, Math.abs(sumA - sumB) / n);
    }
    const rms = Math.sqrt(error / (3 * n));
    // Normalized residual variance equals one minus the pooled
    // contrast/structure term. Compare means separately to catch flat fills.
    const loss = Math.max(0, error - bias) / (Math.max(0, variance) + 3 * n * (255 * 0.03) ** 2);
    // Flag a contrast or shape change above the noise floor, or a colour shift.
    return Math.max(Math.min(loss / limits.structureLoss, rms / limits.rms), maxMean / limits.meanChannel);
  }
  function best(left, right, x, y, initial) {
    let score = initial;
    for (let by = Math.max(0, y - 1); by <= Math.min(h - height, y + 1); by++)
      for (let bx = Math.max(0, x - 1); bx <= Math.min(w - width, x + 1); bx++)
        if (bx !== x || by !== y) score = Math.min(score, distance(left, right, x, y, bx, by));
    return score;
  }
  let flagged = 0,
    worst = null;
  for (let y = 0; ; y = Math.min(y + 4, h - height)) {
    for (let x = 0; ; x = Math.min(x + 4, w - width)) {
      const raw = distance(a, b, x, y, x, y);
      if (raw >= 1) {
        const score = Math.max(best(a, b, x, y, raw), best(b, a, x, y, raw));
        if (score >= 1) {
          const region = { x, y, width, height, score };
          flagged++;
          if (!worst || score > worst.score) worst = region;
          onRegion?.(region);
        }
      }
      if (x === w - width) break;
    }
    if (y === h - height) break;
  }
  return { review: flagged > 0, flagged, worst };
}
