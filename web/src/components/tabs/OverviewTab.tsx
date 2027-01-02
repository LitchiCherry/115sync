import { useState } from 'react';
import StorageArt from '../StorageArt';
import { Button, Card, Space, Typography } from '@douyinfe/semi-ui';
import type { RemoteItem, SyncTaskItem, SystemStats } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import type { PendingItem } from '../../lib/operationsApi';

const { Text } = Typography;

interface OverviewTabProps {
  remote: RemoteItem;
  tasks: SyncTaskItem[];
  stats: SystemStats | null;
  pendingItems?: PendingItem[];
  pendingLoading: boolean;
  onSwitchTab: (tab: 'tasks' | 'history', subView?: 'logs') => void;
  onOpenPending: (item: PendingItem) => void;
  onOpenReauth: () => void;
}

export default function OverviewTab({
  remote,
  tasks,
  stats,
  pendingItems = [],
  pendingLoading,
  onSwitchTab,
  onOpenPending,
  onOpenReauth,
}: OverviewTabProps) {
  const today = stats?.today_by_remote?.[remote.id];
  const running = tasks.filter(({ status }) => ['running', 'scanning', 'diffing', 'queued'].includes(status)).length;
  const paused = tasks.filter(({ status, enabled }) => status === 'paused' || !enabled).length;
  const expired = remote.status === 'auth_expired' &&
    !pendingItems.some(({ kind }) => kind === 'credential_expired');
  const taskErrors = tasks.filter(({ id, status, enabled }) => enabled &&
    (status === 'error' || status === 'circuit_open') &&
    !pendingItems.some(({ task_id }) => task_id === id));

  const [bySize, setBySize] = useState(false);
  const up = bySize ? today?.bytes_up ?? 0 : today?.uploaded_cnt ?? 0;
  const down = bySize ? today?.bytes_down ?? 0 : today?.downloaded_cnt ?? 0;
  const total = up + down;
  const display = (value: number) => !stats ? '—' : bySize ? formatBytes(value) : value.toLocaleString();
  const hasIssues = Boolean(expired || pendingItems.length || taskErrors.length);
  return (
    <div className="cs-overview-focused">
      <div className="cs-overview-summary">
        <section className="cs-daily">
          <header>
            <h2>今日同步</h2>
            <div className="cs-units" role="group" aria-label="今日同步统计方式">
              <button type="button" aria-pressed={!bySize} onClick={() => setBySize(false)}>文件</button>
              <button type="button" aria-pressed={bySize} onClick={() => setBySize(true)}>流量</button>
            </div>
          </header>
          <StorageArt />
          <div className="cs-daily-value">
            <strong key={String(bySize)}>{display(total)}</strong>
            {!bySize && stats && <small>个文件</small>}
          </div>
          <div className="cs-flow-bar" aria-hidden="true" data-empty={!stats || !total}>
            <span style={{ transform: 'scaleX(' + (total ? up / total : 0) + ')' }} />
          </div>
          <div className="cs-flow-key">
            <span>↑ 已上传 <b>{display(up)}</b></span>
            <span>↓ 已下载 <b>{display(down)}</b></span>
          </div>
          <button type="button" className="cs-jump" onClick={() => onSwitchTab('history', 'logs')}>查看记录 <span aria-hidden="true">↗</span></button>
        </section>
        <section className="cs-running">
          <header><h2>任务运行</h2></header>
          <div className="cs-run-stats">
            <div className="cs-task-ring">
              <svg viewBox="0 0 100 100" aria-hidden="true">
                <circle cx="50" cy="50" r="44" />
                <circle cx="50" cy="50" r="44" pathLength="100"
                  strokeDasharray={String(tasks.length ? running / tasks.length * 100 : 0) + ' 100'} />
              </svg>
              <strong>{tasks.length}</strong><small>任务总数</small>
            </div>
            <dl>
              <div><dt>运行中</dt><dd>{running}</dd></div>
              <div><dt>已暂停或停用</dt><dd>{paused}</dd></div>
            </dl>
          </div>
          <button type="button" className="cs-jump" onClick={() => onSwitchTab('tasks')}>查看任务 <span aria-hidden="true">↗</span></button>
        </section>
      </div>
      <Card className={hasIssues ? 'cs-issues has-issues' : 'cs-issues'} title="需要处理">
        {pendingLoading && !pendingItems.length && !expired && !taskErrors.length && <Text type="tertiary">正在加载待处理事项…</Text>}
        {!pendingLoading && !pendingItems.length && !expired && !taskErrors.length && <Text type="secondary">当前没有需要处理的事项</Text>}
        {expired && (
          <div className="cs-overview-issue">
            <div><Text strong>115 凭据已过期</Text><p>{remote.last_error || '重新认证后可恢复同步。'}</p></div>
            <Button size="small" onClick={onOpenReauth}>重新认证</Button>
          </div>
        )}
        {pendingItems.map((item) => (
          <div className="cs-overview-issue" key={item.id}>
            <div><Text strong>{item.title}</Text><p>{item.message}</p></div>
            <Button size="small" onClick={() => onOpenPending(item)}>处理</Button>
          </div>
        ))}
        {taskErrors.length > 0 && (
          <div className="cs-overview-issue">
            <Space vertical align="start" spacing={2}>
              <Text strong>{taskErrors.length} 个任务需要检查</Text>
              <Text type="secondary">{taskErrors[0].last_error || taskErrors[0].local_path}</Text>
            </Space>
            <Button size="small" onClick={() => onSwitchTab('tasks')}>查看任务</Button>
          </div>
        )}
      </Card>
    </div>
  );
}
