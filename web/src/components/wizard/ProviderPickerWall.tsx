import { Card, Col, Row, Typography } from '@douyinfe/semi-ui';
import ProviderIcon from '../ProviderIcon';
import { DriverCapabilityTip } from '../ProviderCapabilities';
import { DRIVER_ORDER } from '../../lib/cloudsync';
import { DRIVER_META, type DriverKey } from '../../lib/format';

const { Text } = Typography;

export interface ProviderPickerWallProps {
  onSelectDriver: (driver: DriverKey) => void;
  selectedDriver?: DriverKey | null;
  title?: string;
  compact?: boolean;
}

export default function ProviderPickerWall({
  onSelectDriver,
  selectedDriver,
  title,
  compact = false,
}: ProviderPickerWallProps) {
  const renderGrid = (drivers: DriverKey[]) => (
    <Row gutter={[compact ? 8 : 10, compact ? 8 : 10]}>
      {drivers.map((drv) => {
        const meta = DRIVER_META[drv];
        const isSelected = selectedDriver === drv;
        return (
          <Col key={drv} xs={24} sm={12} md={8} xl={compact ? 8 : 6}>
            <div
              role="button"
              aria-pressed={isSelected}
              className="os-provider"
              tabIndex={0}
              style={{ cursor: 'pointer', borderRadius: 16 }}
              onClick={() => onSelectDriver(drv)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  onSelectDriver(drv);
                }
              }}
            >
              <Card
                shadows="hover"
                bodyStyle={{ padding: compact ? '10px 12px' : '12px 14px' }}
                style={{
                  borderRadius: 16,
                  boxShadow: isSelected ? '0 0 0 2px var(--semi-color-primary-light-default)' : undefined,
                  borderColor: isSelected ? 'var(--semi-color-primary)' : undefined,
                  backgroundColor: isSelected
                    ? 'var(--semi-color-primary-light-default)'
                    : 'var(--semi-color-bg-1)',
                }}
              >
                <Card.Meta
                  avatar={<ProviderIcon driver={drv} size="md" framed />}
                  title={
                    <span style={{ display: 'flex', alignItems: 'center', gap: 2, minWidth: 0 }}>
                      <Text
                        strong
                        ellipsis={{ showTooltip: true }}
                        style={{
                          display: 'block',
                          minWidth: 0,
                          color: isSelected ? 'var(--semi-color-primary)' : 'var(--semi-color-text-0)',
                        }}
                      >
                        {meta.label}
                      </Text>
                      <DriverCapabilityTip driver={drv} />
                    </span>
                  }
                  description={
                    <Text size="small" type="tertiary" ellipsis={{ showTooltip: true }}>
                      {meta.subtitle}
                    </Text>
                  }
                />
              </Card>
            </div>
          </Col>
        );
      })}
    </Row>
  );

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: compact ? 12 : 16 }}>
      {title && (
        <Text strong className={compact ? 'cs-section-title' : 'cs-page-title'}>
          {title}
        </Text>
      )}

      {renderGrid(DRIVER_ORDER)}
      {selectedDriver === 'pan115' && (
        <div role="note" style={{ padding: '12px 16px', borderRadius: 14, background: 'var(--semi-color-fill-0)' }}>
          <Text strong>Cookie 目录扫描</Text>
          <div style={{ marginTop: 4 }}>
            <Text type="secondary" size="small">普通双向和下载任务首次全量扫描，之后按生活事件复查目录。复制、还原等操作可能需要全量核对。同一账号接口请求至少间隔 2 秒，限流后暂停至少 30 分钟。</Text>
          </div>
        </div>
      )}
    </div>
  );
}
