// Strip terminal escape sequences while keeping the state of a sequence split across log reads.
export function stripActionLogEscapes() {
  let state: 'text' | 'escape' | 'intermediate' | 'csi' | 'string' | 'stringEnd' = 'text';
  return (text: string): string => {
    let plain = '';
    for (const char of text) {
      const code = char.charCodeAt(0);
      switch (state) {
        case 'text':
          if (char === '\x1b') state = 'escape';
          else if (char === '\x9b') state = 'csi';
          else if ('\x90\x98\x9d\x9e\x9f'.includes(char)) state = 'string';
          else if (char !== '\x9c') plain += char;
          break;
        case 'escape':
          if (char === '[') state = 'csi';
          else if (']PX^_'.includes(char)) state = 'string';
          else if (code >= 0x20 && code <= 0x2f) state = 'intermediate';
          else if (char !== '\x1b') state = 'text';
          break;
        case 'intermediate':
        case 'csi': {
          const lastParameter = state === 'intermediate' ? 0x2f : 0x3f;
          if (char === '\x1b') state = 'escape';
          else if (code > lastParameter || code < 0x20) {
            state = 'text';
            if (char === '\n' || char === '\r' || char === '\t') plain += char;
          }
          break;
        }
        case 'string':
          if (char === '\x07' || char === '\x9c') state = 'text';
          else if (char === '\x1b') state = 'stringEnd';
          break;
        case 'stringEnd':
          if (char === '\\' || char === '\x07' || char === '\x9c') state = 'text';
          else if (char !== '\x1b') state = 'string';
          break;
      }
    }
    return plain;
  };
}
