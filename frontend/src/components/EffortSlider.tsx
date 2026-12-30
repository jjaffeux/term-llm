import { useEffect, useState } from 'preact/hooks';

export function EffortSlider({
  efforts,
  effort,
  onChange,
}: {
  efforts: string[];
  effort: string;
  onChange: (effort: string) => void;
}) {
  const selected = Math.max(0, efforts.indexOf(effort));
  const [index, setIndex] = useState(selected);
  useEffect(() => setIndex(selected), [selected, efforts.length]);
  const label = efforts[index] || 'Auto';
  return (
    <div class="effort">
      <div class="runtime-row">
        Effort <span class="runtime-row-value effort-value">{label}</span>
      </div>
      <div
        class="effort-slider"
        style={{ '--effort-position': index / Math.max(1, efforts.length - 1) }}
      >
        <span class="effort-stops" aria-hidden="true">
          {efforts.map((entry) => (
            <i key={entry} />
          ))}
        </span>
        <input
          type="range"
          min={0}
          max={efforts.length - 1}
          step={1}
          value={index}
          aria-label="Reasoning effort"
          aria-valuetext={label}
          onInput={(event) => setIndex(event.currentTarget.valueAsNumber)}
          onChange={(event) => onChange(efforts[event.currentTarget.valueAsNumber])}
        />
      </div>
    </div>
  );
}
