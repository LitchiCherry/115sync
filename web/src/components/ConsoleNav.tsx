import { useLayoutEffect, useRef } from 'react';
import { useGlideIndicator } from './GlideSegment';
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
  const { track: nav, marker } = useGlideIndicator<HTMLElement>(active, mobile, mobile, '[aria-current="page"]');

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
// Every page enters from the right, regardless of sidebar order.
export function usePaneMotion(page: ConnectionTabKey, remote: string | null) {
  const host = useRef<HTMLDivElement>(null);
  const previous = useRef(page);
  const offsets = useRef(new Map<string, number>());
  useLayoutEffect(() => {
    const pane = host.current?.querySelector<HTMLElement>('.semi-tabs-content');
    if (!pane) return;
    const key = JSON.stringify([remote, page]);
    const changed = previous.current !== page;
    previous.current = page;
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');
    const restore = () => { pane.scrollTop = offsets.current.get(key) ?? 0; };
    restore();
    const frame = requestAnimationFrame(restore);
    const animation = changed && !reduce.matches && pane.animate
      ? pane.animate([{ opacity: .45, transform: 'translateX(10px)' },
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
