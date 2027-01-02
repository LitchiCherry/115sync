import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Button,
  List,
  Popover,
  Progress,
  SideSheet,
  Space,
  Tag,
  Typography,
} from '@douyinfe/semi-ui';
import {
  IconArrowDown,
  IconArrowUp,
  IconTickCircle,
} from '@douyinfe/semi-icons';
import {
  type ActiveTransfer,
  type RemoteItem,
  type SyncTaskItem,
} from '../lib/api';
import type { SpeedSample } from '../lib/ws';
import { formatBytes, formatDuration, formatSpeed } from '../lib/format';
import { useViewport } from '../lib/useViewport';
import SpeedChart from './SpeedChart';

const { Text } = Typography;

export interface ActivityPopoverProps {
  speedHistory: SpeedSample[];
  activeTransfers: ActiveTransfer[];
  remotes: RemoteItem[];
  tasks: SyncTaskItem[];
}

export default function ActivityPopover({
  speedHistory,
  activeTransfers,
  remotes,
  tasks,
}: ActivityPopoverProps) {
  const { isMobile, isCompact } = useViewport();
  const [open, setOpen] = useState(false);

  const anchor = useRef<HTMLSpanElement>(null);
  const restoreTrigger = () => requestAnimationFrame(() => anchor.current?.closest('button')?.focus({ preventScroll: true }));
  useEffect(() => {
    if (!open || isMobile) return;
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      setOpen(false);
      anchor.current?.closest('button')?.focus({ preventScroll: true });
    };
    document.addEventListener('keydown', escape);
    return () => document.removeEventListener('keydown', escape);
  }, [open, isMobile]);

  const remoteMap = useMemo(() => {
    const map = new Map<string, RemoteItem>();
    remotes.forEach((r) => map.set(r.id, r));
    return map;
  }, [remotes]);

  const taskMap = useMemo(() => {
    const map = new Map<string, SyncTaskItem>();
    tasks.forEach((t) => map.set(t.id, t));
    return map;
  }, [tasks]);

  const isSyncing = activeTransfers.length > 0;

  const { upBps, downBps } = useMemo(() => {
    let up = 0;
    let down = 0;
    for (const item of activeTransfers) {
      if (item.direction === 'download') {
        down += Math.max(0, item.speed_bps || 0);
      } else {
        up += Math.max(0, item.speed_bps || 0);
      }
    }
    const latest = speedHistory[speedHistory.length - 1];
    if (up === 0 && down === 0 && latest) {
      up = Math.max(0, latest.upBps || 0);
      down = Math.max(0, latest.downBps || 0);
    }
    return { upBps: up, downBps: down };
  }, [activeTransfers, speedHistory]);

  const visibleTransfers = activeTransfers.slice(0, 4);

  const popoverContent = (
    <div className="cs-popover-body">
      <div className="cs-popover-head">
        <Space spacing={8} align="center">
          {!isMobile && <Text strong className="cs-section-title">实时活动</Text>}
          <Tag size="small" color={isSyncing ? 'blue' : 'grey'} type="light">
            {isSyncing ? `传输中 · ${activeTransfers.length}` : '空闲'}
          </Tag>
        </Space>
        <Text size="small" type="secondary" className="cs-mono">
          ↑ {formatSpeed(upBps)} · ↓ {formatSpeed(downBps)}
        </Text>
      </div>

      <div className="cs-popover-scroll">
        <SpeedChart samples={speedHistory} height={76} />

        <div className="cs-popover-section">
          <div className="cs-popover-section-head">
            <Text strong>正在传输</Text>
            {activeTransfers.length > 4 && (
              <Text size="small" type="tertiary">
                仅展示前 4 项
              </Text>
            )}
          </div>
          {visibleTransfers.length > 0 ? (
            <List
              size="small"
              bordered
              dataSource={visibleTransfers}
              renderItem={(tr, idx) => {
                const pct =
                  tr.bytes_total > 0
                    ? Math.min(100, Math.round((tr.bytes_done / tr.bytes_total) * 100))
                    : 0;
                const isUpload = tr.direction !== 'download';
                const task = taskMap.get(tr.task_id);
                const remote = task ? remoteMap.get(task.remote_id) : undefined;
                const ownerLabel = remote
                  ? `${remote.name} · ${task?.local_path ?? tr.task_id.slice(0, 8)}`
                  : (task?.local_path ?? tr.task_id.slice(0, 8));

                return (
                  <List.Item
                    key={`${tr.task_id}-${tr.rel_path}-${idx}`}
                    style={{ padding: '7px 10px' }}
                    main={
                      <div style={{ width: '100%', display: 'flex', flexDirection: 'column', gap: 4 }}>
                        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, minWidth: 0 }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0, flex: 1 }}>
                            {isUpload ? (
                              <IconArrowUp size="small" style={{ color: 'var(--semi-color-primary)', flexShrink: 0 }} />
                            ) : (
                              <IconArrowDown size="small" style={{ color: 'var(--semi-color-text-2)', flexShrink: 0 }} />
                            )}
                            <Text
                              className="cs-mono"
                              ellipsis={{ showTooltip: true }}
                              style={{ minWidth: 0, flex: 1 }}
                            >
                              {tr.rel_path}
                            </Text>
                          </div>
                          <Text strong className="cs-mono" style={{ flexShrink: 0 }}>
                            {formatSpeed(tr.speed_bps)}
                          </Text>
                        </div>
                        <Progress
                          percent={pct}
                          size="small"
                          stroke={isUpload ? 'var(--semi-color-primary)' : 'var(--semi-color-success)'}
                          aria-label={tr.rel_path}
                        />
                        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, minWidth: 0 }}>
                          <Text size="small" type="tertiary" ellipsis style={{ minWidth: 0, flex: 1 }}>
                            {ownerLabel}
                          </Text>
                          <Text size="small" type="tertiary" className="cs-mono" style={{ flexShrink: 0 }}>
                            {formatBytes(tr.bytes_done)} / {formatBytes(tr.bytes_total)} ·{' '}
                            {tr.eta_sec > 0 ? formatDuration(tr.eta_sec) : '计算中'}
                          </Text>
                        </div>
                      </div>
                    }
                  />
                );
              }}
            />
          ) : (
            <div className="cs-popover-empty">
              <span className="cs-popover-empty-icon is-idle" aria-hidden="true">
                <IconTickCircle size="small" />
              </span>
              <Text strong size="small">当前无活跃传输</Text>
            </div>
          )}
        </div>

      </div>
    </div>
  );

  const triggerButton = (
    <Button
      size="small"
      theme="light"
      type="tertiary"
      className={`cs-activity-trigger${isCompact ? ' is-compact' : ''}${open ? ' is-open' : ''}`}
      onClick={isMobile ? () => setOpen(true) : undefined}
      aria-label="查看实时活动与传输状态" aria-expanded={open}
    >
      <span ref={anchor} className="cs-activity-speeds cs-mono">
        {isCompact && !isSyncing && upBps === 0 && downBps === 0 ? (
          <span className="cs-activity-speed-item">空闲</span>
        ) : (
          <>
            <span className={`cs-activity-speed-item${upBps > 0 ? ' is-active' : ''}`}>
              <span className="cs-activity-arrow-up" aria-hidden="true">↑</span>
              <span>{formatSpeed(upBps)}</span>
            </span>
            {!isCompact && (
              <span className="cs-activity-sep" aria-hidden="true">·</span>
            )}
            <span className={`cs-activity-speed-item${downBps > 0 ? ' is-active' : ''}`}>
              <span className="cs-activity-arrow-down" aria-hidden="true">↓</span>
              <span>{formatSpeed(downBps)}</span>
            </span>
            {isSyncing && !isCompact && (
              <span className="cs-activity-count" title={`${activeTransfers.length} 项正在传输`}>
                {activeTransfers.length}
              </span>
            )}
          </>
        )}
      </span>
    </Button>
  );

  if (isMobile) {
    return (
      <>
        {triggerButton}
        <SideSheet
          placement="bottom"
          visible={open}
          onCancel={() => { setOpen(false); restoreTrigger(); }}
          height="min(80dvh, 620px)"
          title="实时活动与传输状态"
          className="cs-mobile-sheet"
        >
          {popoverContent}
        </SideSheet>
      </>
    );
  }

  return (
    <Popover
      trigger="click"
      position="bottomRight"
      spacing={8}
      className="cs-activity-popover-wrapper"
      contentClassName="cs-activity-popover"
      visible={open}
      onVisibleChange={setOpen}
      content={popoverContent}
      rePosKey={String(visibleTransfers.length)}
      stopPropagation
    >
      {triggerButton}
    </Popover>
  );
}
