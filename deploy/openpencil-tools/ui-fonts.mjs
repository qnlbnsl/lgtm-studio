// The pinned command line asks for CSS and then for each font file. Only
// answer from the fonts that the managed preview actually loaded.
const { Capture } = await Bun.file('arguments.json').json();
const fonts = Capture.fonts || [];
globalThis.fetch = async input => {
  const url = new URL(typeof input === 'string' ? input : input.url ?? input.href);
  if (url.hostname === 'fonts.googleapis.com') {
    const family = url.searchParams.get('family')?.split(':')[0];
    const css = fonts.map((face, i) => {
      if (face.family !== family || !/^[\w .-]+$/.test(family) ||
          !/^[\w -]+$/.test(face.weight + face.style)) return '';
      const range = /^[\w +?,*-]+$/.test(face.range || '') ? face.range : 'U+0000-10FFFF';
      const format = face.data.startsWith('d09GMg') ? 'woff2' : 'truetype';
      return `/* latin */\n@font-face {\n  font-family: '${family}';\n  font-style: ${face.style};\n  font-weight: ${face.weight};\n  font-display: swap;\n  src: url(https://fonts.gstatic.com/${i}.${format}) format('${format}');\n  unicode-range: ${range};\n}`;
    }).join('\n');
    return new Response(css, { headers: { 'content-type': 'text/css' } });
  }
  const index = /^\/(\d+)\./.exec(url.pathname)?.[1];
  if (url.hostname === 'fonts.gstatic.com' && fonts[index]) return new Response(Buffer.from(fonts[index].data, 'base64'));
  return new Response(null, { status: 404 });
};
