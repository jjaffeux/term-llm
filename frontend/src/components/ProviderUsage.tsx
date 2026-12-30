import type { ProviderLimit } from '../api/provider-settings';
import { ContextRing } from './ContextRing';

const minute = 60_000;

const tone = (percent: number) => (percent >= 90 ? 'hot' : percent >= 70 ? 'warm' : 'calm');

function untilReset(resetsAt: number) {
  const minutes = Math.ceil((resetsAt * 1000 - Date.now()) / minute);
  if (minutes <= 0) return '';
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor(minutes / 60) % 24;
  const parts = [
    days && `${days}d`,
    hours && `${hours}h`,
    !days && minutes % 60 && `${minutes % 60}m`,
  ];
  return `resets in ${parts.filter(Boolean).join(' ')}`;
}

export function ProviderUsageButton({
  name,
  limits,
  open,
  onToggle,
}: {
  name: string;
  limits: ProviderLimit[];
  open: boolean;
  onToggle: () => void;
}) {
  const used = Math.max(...limits.map(({ used_percent: percent }) => percent));
  return (
    <button
      class="provider-usage"
      type="button"
      data-tone={tone(used)}
      aria-expanded={open}
      aria-label={`${name} usage, ${used}% used`}
      onClick={onToggle}
    >
      <ContextRing reading={{ fill: used / 100 }} size={16} stroke={2.25} />
      {used}%
    </button>
  );
}

export function ProviderLimits({ name, limits }: { name: string; limits: ProviderLimit[] }) {
  return (
    <ul class="provider-limits" aria-label={`${name} limits`}>
      {limits.map(({ name: limit, used_percent: used, detail, resets_at: resetsAt }) => (
        <li key={limit} data-tone={tone(used)}>
          <span class="provider-limit-name">{limit}</span>
          <span class="provider-limit-used">{used}%</span>
          <span class="provider-limit-bar" aria-hidden="true">
            <span style={{ width: `${used}%` }} />
          </span>
          <span class="provider-limit-detail">
            {[detail, resetsAt && untilReset(resetsAt)].filter(Boolean).join(' · ')}
          </span>
        </li>
      ))}
    </ul>
  );
}
