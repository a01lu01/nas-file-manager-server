import { useState } from 'react';
import { X } from 'lucide-react';
import { splitTerms, validTermList } from './size-input';

/**
 * 芯片式关键词列表输入：支持回车/英文逗号新增、粘贴逗号列表拆分、退格删除与 UTF-8 字节实时校验。
 */
export function TagListField({
  id,
  label,
  value,
  placeholder,
  disabled = false,
  invalid = false,
  onChange,
}: {
  id: string;
  label: string;
  value: string;
  placeholder: string;
  disabled?: boolean;
  invalid?: boolean;
  onChange: (next: string) => void;
}) {
  const [draft, setDraft] = useState('');
  const terms = splitTerms(value);
  const hasError = invalid || !validTermList(value);

  function addRaw(raw: string) {
    const incoming = splitTerms(raw);
    if (!incoming.length) return;
    const seen = new Set(terms.map(item => item.toLowerCase()));
    const merged = [...terms];
    for (const item of incoming) {
      const k = item.toLowerCase();
      if (seen.has(k)) continue;
      seen.add(k);
      merged.push(item);
    }
    onChange(merged.join(','));
  }

  function removeAt(index: number) {
    onChange(terms.filter((_, i) => i !== index).join(','));
  }

  return (
    <div className={`mf-tags-box${hasError ? ' is-invalid' : ''}${disabled ? ' is-disabled' : ''}`}>
      {terms.map((term, idx) => (
        <span className="mf-tag-chip" key={`${term}-${idx}`}>
          <span>{term}</span>
          {!disabled ? (
            <button
              type="button"
              aria-label={`Remove ${term}`}
              onClick={() => removeAt(idx)}
            >
              <X size={12} aria-hidden="true" />
            </button>
          ) : null}
        </span>
      ))}
      <input
        id={id}
        data-field-id={id}
        type="text"
        aria-label={label}
        aria-invalid={hasError || undefined}
        disabled={disabled}
        value={draft}
        placeholder={terms.length ? '' : placeholder}
        onChange={e => {
          const val = e.target.value;
          if (val.includes(',')) {
            const parts = val.split(',');
            const tail = parts.pop() ?? '';
            addRaw(parts.join(','));
            setDraft(tail);
          } else {
            setDraft(val);
          }
        }}
        onKeyDown={e => {
          if (e.key === 'Enter') {
            e.preventDefault();
            if (draft.trim()) {
              addRaw(draft);
              setDraft('');
            }
          } else if (e.key === 'Backspace' && !draft && terms.length > 0) {
            removeAt(terms.length - 1);
          }
        }}
        onBlur={() => {
          if (draft.trim()) {
            addRaw(draft);
            setDraft('');
          }
        }}
        onPaste={e => {
          const pasted = e.clipboardData.getData('text');
          if (pasted.includes(',') || pasted.includes('\n')) {
            e.preventDefault();
            addRaw(pasted.replaceAll('\n', ','));
            setDraft('');
          }
        }}
      />
    </div>
  );
}
