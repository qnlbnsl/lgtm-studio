import { useLayoutEffect, useRef, useState } from 'preact/hooks';

type Layout = 'wide' | 'sheet' | 'single';

// The side panel needs the Models area to be at least 860 pixels wide: 200 for labels, 316 for three choices and 344 for the panel.
// A narrower area opens the selection as a sheet. A window under 760 pixels, or an area under 560, shows one complexity.
const layoutFor = (area: number): Layout => innerWidth < 760 || area < 560 ? 'single' : area < 860 ? 'sheet' : 'wide';

/** Observe the width of the Models area only; rendering a sheet or a different column must not choose the mode. */
export function useModelsLayout() {
  const root = useRef<HTMLFieldSetElement>(null);
  const [layout, setLayout] = useState<Layout>(() => innerWidth < 760 ? 'single' : innerWidth < 1024 ? 'sheet' : 'wide');
  useLayoutEffect(() => {
    const element = root.current!;
    const update = () => setLayout(layoutFor(element.getBoundingClientRect().width));
    update();
    const observer = new ResizeObserver(update);
    observer.observe(element, { box: 'border-box' });
    addEventListener('resize', update);
    return () => { observer.disconnect(); removeEventListener('resize', update); };
  }, []);
  return { root, layout, sheet: layout !== 'wide', oneColumn: layout === 'single' };
}
