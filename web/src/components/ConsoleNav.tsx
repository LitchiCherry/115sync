import { useLayoutEffect, useRef } from 'react';
import { IconCalendar, IconHistory, IconMenu, IconSetting, IconSync } from '@douyinfe/semi-icons';

export const consolePages = [
  { key: 'overview', title: '连接总览', short: '总览', icon: IconMenu },
  { key: 'tasks', title: '任务列表', short: '任务', icon: IconSync },
  { key: 'history', title: '历史记录', short: '历史', icon: IconHistory },
  { key: 'schedule', title: '同步计划', short: '计划', icon: IconCalendar },
  { key: 'settings', title: '连接设置', short: '设置', icon: IconSetting },
] as const;
export type ConnectionTabKey = typeof consolePages[number]['key'];

interface Props {
  active: ConnectionTabKey;
  mobile: boolean;
  taskCount: number;
  conflicts: number;
  select: (page: ConnectionTabKey) => void;
}

export default function ConsoleNav({ active, mobile, taskCount, conflicts, select }: Props) {
  const nav = useRef<HTMLElement>(null);
  const marker = useRef<HTMLSpanElement>(null);
  const last = useRef(active);
  const motion = useRef<Animation | undefined>(undefined);
  useLayoutEffect(() => {
    const track = nav.current;
    const pill = marker.current;
    const target = track?.querySelector<HTMLElement>('[aria-current="page"]');
    if (!track || !pill || !target) return;
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    const place = (animate: boolean) => {
      const start = pill.getBoundingClientRect();
      motion.current?.cancel();
      Object.assign(pill.style, {
        left: target.offsetLeft + 'px', top: target.offsetTop + 'px',
        width: target.offsetWidth + 'px', height: target.offsetHeight + 'px',
      });
      if (!animate || reduce.matches || !pill.animate || !start.width) return;
      const end = pill.getBoundingClientRect();
      const dx = start.left - end.left;
      const dy = start.top - end.top;
      motion.current = pill.animate([
        { transform: 'translate(' + dx + 'px,' + dy + 'px)' },
        { transform: 'translate(' + dx * .38 + 'px,' + dy * .38 + 'px) ' + (mobile ? 'scale(1.16,.94)' : 'scale(.97,1.14)'), offset: .48 },
        { transform: 'none' },
      ], { duration: target.matches(':focus-visible') ? 190 : mobile ? 420 : 280, easing: 'cubic-bezier(.32,.72,0,1)' });
    };
    place(last.current !== active);
    last.current = active;
    const update = () => {
      if (pill.offsetLeft !== target.offsetLeft || pill.offsetTop !== target.offsetTop ||
          pill.offsetWidth !== target.offsetWidth || pill.offsetHeight !== target.offsetHeight) place(false);
    };
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(update);
    observer?.observe(track);
    observer?.observe(target);
    const stop = () => motion.current?.cancel();
    reduce.addEventListener?.('change', stop);
    return () => {
      observer?.disconnect();
      reduce.removeEventListener?.('change', stop);
    };
  }, [active, mobile]);

  return (
    <nav ref={nav} className={mobile ? 'cs-dock' : 'cs-console-nav'} aria-label={mobile ? '页面导航' : '连接导航'}>
      <span ref={marker} className="cs-nav-pill" aria-hidden="true" />
      {consolePages.map(({ key, title, short, icon: Icon }) => (
        <button key={key} type="button" aria-current={key === active ? 'page' : undefined}
          onClick={() => select(key)}
          onKeyDown={event => {
            const buttons = Array.from(nav.current!.querySelectorAll('button'));
            const index = buttons.indexOf(event.currentTarget);
            const step = mobile ? ['ArrowLeft', 'ArrowRight'] : ['ArrowUp', 'ArrowDown'];
            if (!step.includes(event.key) && !['Home', 'End'].includes(event.key)) return;
            event.preventDefault();
            buttons[event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 :
              (index + (event.key === step[0] ? -1 : 1) + buttons.length) % buttons.length].focus();
          }}>
          <Icon /><span>{mobile ? short : title}</span>
          {!mobile && key === 'tasks' && <small>{taskCount}</small>}
          {key === 'history' && conflicts > 0 && <small className="cs-console-attention">{conflicts}</small>}
        </button>
      ))}
    </nav>
  );
}

// Animate only the scrolling region. Navigation still passes through the
// existing dirty-form guard, and polling never replays the transition.
export function usePaneMotion(page: ConnectionTabKey, remote: string | null) {
  const host = useRef<HTMLDivElement>(null);
  const previous = useRef(page);
  const offsets = useRef(new Map<string, number>());
  useLayoutEffect(() => {
    const pane = host.current?.querySelector<HTMLElement>('.semi-tabs-content');
    if (!pane) return;
    const key = JSON.stringify([remote, page]);
    const index = (p: ConnectionTabKey) => consolePages.findIndex(item => item.key === p);
    const direction = Math.sign(index(page) - index(previous.current));
    previous.current = page;
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    const restore = () => { pane.scrollTop = offsets.current.get(key) ?? 0; };
    restore();
    const frame = requestAnimationFrame(restore);
    const animation = direction && !reduce.matches && pane.animate
      ? pane.animate([{ opacity: .45, transform: 'translateX(' + direction * 14 + 'px)' },
          { opacity: 1, transform: 'none' }],
        { duration: window.innerWidth < 800 ? 340 : 235, easing: 'cubic-bezier(.32,.72,0,1)' })
      : undefined;
    const stop = () => animation?.cancel();
    reduce.addEventListener?.('change', stop);
    return () => {
      cancelAnimationFrame(frame);
      offsets.current.set(key, pane.scrollTop);
      reduce.removeEventListener?.('change', stop);
      stop();
    };
  }, [page, remote]);
  return host;
}
