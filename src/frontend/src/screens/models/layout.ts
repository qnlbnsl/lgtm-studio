import { useLayoutEffect, useRef, useState } from 'preact/hooks';

type Layout = 'wide' | 'sheet' | 'single';

const layoutForWidth = (width: number): Layout => width < 760 ? 'single' : width < 1024 ? 'sheet' : 'wide';

/** Observe width only; rendering a sheet or a different column must not choose the mode. */
export function useModelsLayout(contained: boolean) {
  const root = useRef<HTMLFieldSetElement>(null);
  const [layout, setLayout] = useState<Layout>(() => layoutForWidth(innerWidth));
  useLayoutEffect(() => {
    const element = root.current!;
    const update = () => setLayout(layoutForWidth(contained ? element.getBoundingClientRect().width : innerWidth));
    update();
    const observer = new ResizeObserver((entries) => {
      // A height change from the table or sheet has no bearing on the layout.
      const width = entries.find((entry) => entry.target === element)?.borderBoxSize[0]?.inlineSize;
      if (contained && width !== undefined) setLayout(layoutForWidth(width));
      else update();
    });
    if (contained) observer.observe(element, { box: 'border-box' });
    addEventListener('resize', update);
    return () => { observer.disconnect(); removeEventListener('resize', update); };
  }, [contained]);
  return { root, layout, sheet: layout !== 'wide', oneColumn: layout === 'single' };
}
