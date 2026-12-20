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

  return (
    <div className="cs-overview-focused">
      <div className="cs-overview-summary">
        <Card title="今日同步" headerExtraContent={
          <Button size="small" theme="borderless" onClick={() => onSwitchTab('history', 'logs')}>查看记录</Button>
        }>
          <dl className="cs-overview-facts">
            <div><dt>已上传</dt><dd>{today?.uploaded_cnt ?? (stats ? 0 : '—')} <small>个文件</small></dd></div>
            <div><dt>已下载</dt><dd>{today?.downloaded_cnt ?? (stats ? 0 : '—')} <small>个文件</small></dd></div>
            <div><dt>传输流量</dt><dd>{stats ? formatBytes((today?.bytes_up ?? 0) + (today?.bytes_down ?? 0)) : '—'}</dd></div>
          </dl>
        </Card>
        <Card title="任务运行" headerExtraContent={
          <Button size="small" theme="borderless" onClick={() => onSwitchTab('tasks')}>查看任务</Button>
        }>
          <dl className="cs-overview-facts">
            <div><dt>任务总数</dt><dd>{tasks.length}</dd></div>
            <div><dt>运行中</dt><dd>{running}</dd></div>
            <div><dt>已暂停或停用</dt><dd>{paused}</dd></div>
          </dl>
        </Card>
      </div>
      <Card title="需要处理">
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
