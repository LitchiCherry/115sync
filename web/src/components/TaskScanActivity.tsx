import { useQuery } from '@tanstack/react-query';
import { Typography } from '@douyinfe/semi-ui';
import { api, type ScanSideProgress, type SyncTaskItem, type TaskScanProgress } from '../lib/api';

const { Text } = Typography;

export function isScanActive(status: string) {
  return status === 'scanning' || status === 'diffing';
}

export function useTaskScanProgress(tasks: SyncTaskItem[]) {
  return useQuery({
    queryKey: ['active-scan-progress'],
    queryFn: api.getActiveTransfers,
    enabled: tasks.some((task) => isScanActive(task.status)),
    refetchInterval: 1000,
  });
}

function ScanSide({ label, side }: { label: string; side: ScanSideProgress }) {
  const location = side.directory || '/';
  const item = side.last_name || side.file;
  return (
    <div style={{ minWidth: 0 }}>
      <Text size="small" type="secondary">
        {label} · {side.dirs} 个目录 · {side.files} 个文件
        {side.page ? ` · ${side.phase}第 ${side.page} 页` : side.listing ? ' · 等待目录数据' : ''}
      </Text>
      <Text
        size="small"
        type="tertiary"
        className="cs-mono"
        ellipsis={{ showTooltip: true }}
        style={{ display: 'block' }}
      >
        {location}{item ? ` · ${item}` : ''}
      </Text>
    </div>
  );
}

export function TaskScanActivity({ scan, sampledAt }: { scan: TaskScanProgress; sampledAt: number }) {
  const elapsed = Math.max(0, Math.floor((sampledAt - Date.parse(scan.started_at)) / 1000));
  return (
    <div style={{ display: 'grid', gap: 4, minWidth: 0, width: '100%' }}>
      <Text size="small" type="tertiary">
        {scan.comparison_step ? `${scan.comparison_step} · 已核验 ${scan.verified_files ?? 0} 个文件` : '扫描目录'}
        {' · '}已用时 {elapsed} 秒
      </Text>
      {scan.checking_path && (
        <Text size="small" className="cs-mono" ellipsis={{ showTooltip: true }} style={{ display: 'block' }}>
          {scan.checking_path}
        </Text>
      )}
      <ScanSide label="本地" side={scan.local} />
      <ScanSide label="云端" side={scan.remote} />
    </div>
  );
}
