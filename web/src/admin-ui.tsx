import type { ReactNode } from 'react';
import { ChevronDown, Search, type LucideIcon } from 'lucide-react';

export function CardHeading({
  icon: Icon,
  title,
  count,
  description,
  children,
}: {
  icon: LucideIcon;
  title: string;
  count?: ReactNode;
  description?: string;
  children?: ReactNode;
}) {
  return (
    <header className="settings-card-header">
      <div className="settings-card-title">
        <Icon size={18} aria-hidden="true" />
        <div>
          <h3>
            {title}
            {count != null && <span className="settings-count-pill">{count}</span>}
          </h3>
          {description && <p className="settings-card-desc">{description}</p>}
        </div>
      </div>
      {children}
    </header>
  );
}

export function ListSearch({
  label,
  value,
  change,
}: {
  label: string;
  value: string;
  change: (value: string) => void;
}) {
  return (
    <label className="search admin-search">
      <Search size={16} aria-hidden="true" />
      <input
        type="search"
        aria-label={label}
        placeholder={label}
        value={value}
        onChange={(e) => change(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && !e.nativeEvent.isComposing) e.preventDefault();
        }}
      />
    </label>
  );
}

export function StatusBadge({
  tone = '',
  children,
}: {
  tone?: 'ok' | 'warn' | 'active' | 'danger' | '';
  children: ReactNode;
}) {
  return <span className={tone ? 'monitor-badge is-' + tone : 'monitor-badge'}>{children}</span>;
}

export function OptionSwitch({
  label,
  checked,
  disabled,
  change,
}: {
  label: string;
  checked: boolean;
  disabled?: boolean;
  change: (next: boolean) => void;
}) {
  return (
    <label className="admin-option">
      <span className="settings-switch">
        <input
          type="checkbox"
          role="switch"
          checked={checked}
          disabled={disabled}
          onChange={(e) => change(e.target.checked)}
        />
        <span className="settings-switch-track" aria-hidden="true" />
      </span>
      {label}
    </label>
  );
}

export function FolderGroup({
  label,
  count,
  closed,
  toggle,
  action,
  children,
}: {
  label: string;
  count: number;
  closed: boolean;
  toggle: () => void;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className={'location-group settings-accordion' + (closed ? '' : ' is-open')}>
      <div className="settings-accordion-trigger">
        <button type="button" className="settings-accordion-title" aria-expanded={!closed} onClick={toggle}>
          <ChevronDown size={16} aria-hidden="true" />
          <strong>{label}</strong>
          <span className="settings-count-pill">{count}</span>
        </button>
        {action}
      </div>
      {!closed && children}
    </section>
  );
}
