import { useLayoutEffect, useRef, type RefObject } from 'react';

const ease = 'cubic-bezier(.32,.72,0,1)';

// One physical highlight, retargeted from its actual rendered bounds.
// Does not replace the buttons or alter their hit regions.
export function useGlideIndicator<T extends HTMLElement>(
  active: string, mobile: boolean, horizontal: boolean, selector: string,
): { track: RefObject<T>; marker: RefObject<HTMLSpanElement> } {
  const track = useRef<T>(null);
  const marker = useRef<HTMLSpanElement>(null);
  const previous = useRef(active);
  const motion = useRef<Animation | undefined>();
  useLayoutEffect(() => {
    const host = track.current;
    const pill = marker.current;
    const target = host?.querySelector<HTMLElement>(selector);
    if (!host || !pill || !target) return;
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    const place = (animate: boolean) => {
      const start = pill.getBoundingClientRect();
      motion.current?.cancel();
      Object.assign(pill.style, {
        left: target.offsetLeft + 'px', top: target.offsetTop + 'px',
        width: target.offsetWidth + 'px', height: target.offsetHeight + 'px',
      });
      if (!animate || reduce.matches || !pill.animate || !start.width || !start.height) return;
      const end = pill.getBoundingClientRect();
      if (!end.width || !end.height) return;
      const dx = start.left - end.left, dy = start.top - end.top;
      const sx = start.width / end.width, sy = start.height / end.height;
      motion.current = pill.animate([
        { transform: `translate(${dx}px,${dy}px) scale(${sx},${sy})` },
        { transform: `translate(${dx * .34}px,${dy * .34}px) scale(${horizontal ? 1.12 : .96},${horizontal ? .94 : 1.12})`, offset: .48 },
        { transform: 'none' },
      ], { duration: target.matches(':focus-visible') ? 190 : mobile ? 420 : 280, easing: ease });
    };
    place(previous.current !== active);
    previous.current = active;
    const resize = () => {
      if (pill.offsetLeft !== target.offsetLeft || pill.offsetTop !== target.offsetTop ||
          pill.offsetWidth !== target.offsetWidth || pill.offsetHeight !== target.offsetHeight) place(false);
    };
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(resize);
    observer?.observe(host);
    observer?.observe(target);
    const stop = () => motion.current?.cancel();
    reduce.addEventListener?.('change', stop);
    return () => {
      observer?.disconnect();
      reduce.removeEventListener?.('change', stop);
    };
  }, [active, mobile, horizontal, selector]);
  return { track, marker };
}

export default function GlideSegment<K extends string>({
  value, options, onChange, label, mobile = false,
}: {
  value: K;
  options: ReadonlyArray<{ value: K; label: string }>;
  onChange: (value: K) => void;
  label: string;
  mobile?: boolean;
}) {
  const { track, marker } = useGlideIndicator<HTMLDivElement>(value, mobile, true, '[aria-pressed="true"]');
  return (
    <div ref={track} className="cs-glide-segment" role="group" aria-label={label}>
      <span ref={marker} className="cs-glide-marker" aria-hidden="true" />
      {options.map(({ value: key, label }, index) => (
        <button key={key} type="button" aria-pressed={key === value}
          onClick={() => onChange(key)}
          onKeyDown={event => {
            const keys = ['ArrowLeft','ArrowRight','Home','End'];
            if (!keys.includes(event.key)) return;
            event.preventDefault();
            const next = event.key === 'Home' ? 0 : event.key === 'End' ? options.length - 1 :
              (index + (event.key === 'ArrowLeft' ? -1 : 1) + options.length) % options.length;
            onChange(options[next].value);
            track.current?.querySelectorAll('button')[next]?.focus();
          }}>{label}</button>
      ))}
    </div>
  );
}
