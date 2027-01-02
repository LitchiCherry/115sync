import { useState } from 'react';
import StorageArt from '../StorageArt';
import { Button, Card, Space, Typography } from '@douyinfe/semi-ui';
import type { RemoteItem, SyncTaskItem, SystemStats } from '../../lib/api';
import GlideSegment from '../GlideSegment';
import { useViewport } from '../../lib/useViewport';
import { formatBytes, formatTimestamp } from '../../lib/format';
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

  const { isMobile } = useViewport();
  const [bySize, setBySize] = useState(false);
  const lastSync = Math.max(0, ...tasks.map(task => task.last_sync_at || 0));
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
            <GlideSegment value={bySize ? 'bytes' : 'files'}
              options={[{ value:'files', label:'文件' }, { value:'bytes', label:'流量' }]}
              onChange={value => setBySize(value === 'bytes')} label="今日同步统计方式" mobile={isMobile} />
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
        </section>
        <section className="cs-running">
          <header><h2>任务运行</h2><button type="button" className="cs-overview-link" onClick={() => onSwitchTab('tasks')} aria-label="查看任务">↗</button></header>
          <div className="cs-running-value"><strong>{running}</strong><span> / {tasks.length} 个任务运行中</span></div>
          {tasks.length > 0 && <div className="cs-overview-task-bar" aria-hidden="true"><span style={{transform: `scaleX(${running / tasks.length})`}} /></div>}
          <div className="cs-running-meta">已暂停或停用 <b>{paused}</b></div>
        </section>
        <section className="cs-latest">
          <header><h2>最近同步</h2><button type="button" className="cs-overview-link" onClick={() => onSwitchTab('history','logs')} aria-label="查看记录">↗</button></header>
          <strong>{lastSync ? formatTimestamp(lastSync) : '尚未同步'}</strong>
        </section>
      </div>
      <Card className={hasIssues ? 'cs-issues has-issues' : 'cs-issues'} title={<span className="cs-issue-heading"><span className="cs-issue-label">需要处理</span>{hasIssues && <span>{pendingItems.length + taskErrors.length + Number(expired)}</span>}</span>}>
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
