import { AgentRole } from '@lgtm/api/agents';
import { ChatScope, type Chat } from '@lgtm/api/chats';
import { useRef, useState } from 'preact/hooks';
import { Icon } from './lib';
import { levelId, type Level, type LevelKey, type Skill } from './server/agent-files';
import { chatsOffered, useChats } from './server/chats';
import { StudioSetup } from './screens/global-chat';
import { ChatConversation, chatStatus, useNewChatFocus } from './screens/scoped-chat';
import { t } from './texts';
import type { State } from './types';
import './css/skills-chat.css';

// The level groups history only. The runtime gives this chat a read-only scratch folder.
// Never pass a level, an attachment or a tool secret through to the chat.
function excerpt(skill: Skill) {
  return {
    name: skill.name,
    roles: skill.roles.length ? skill.roles.map((role) => AgentRole[role]) : ['all'],
    additionalFiles: skill.files.length,
    excerpt: Array.from(skill.text).slice(0, 512).join(''),
  };
}

interface Props { s: State; levelKey: LevelKey; level: Level }

export function SkillsChat(props: Props) {
  if (!chatsOffered() || levelId(props.levelKey) !== levelId(props.level)) return null;
  return <SkillsPanel key={levelId(props.levelKey)} {...props} />;
}

function SkillsPanel(props: Props) {
  const [open, setOpen] = useState(false);
  const label = t(open ? 'chats.skills.close' : 'chats.skills.open');
  return <section class="svc-section af-part skills-chat" aria-label={t('chats.skills.title')}>
    <button type="button" class="btn" aria-expanded={open} onClick={() => setOpen(!open)}>
      <Icon name="message-square" size={15} />{label}
    </button>
    {open && <SkillsSession {...props} close={() => setOpen(false)} />}
  </section>;
}

function SkillsSession({ s, levelKey, level, close }: Props & { close: () => void }) {
  const skillsLevel = levelId(levelKey);
  const { chats, loading, error, refresh, supportsSkills } = useChats({ scope: ChatScope.GLOBAL });
  const history = chats.filter((chat) => chat.skillsLevel === skillsLevel);
  const [selected, setSelected] = useState<Chat>();
  const [pending, setPending] = useState(false);
  const panel = useRef<HTMLDivElement>(null);
  const focusCreated = useNewChatFocus(panel, selected?.id);
  const current = selected && (history.find((chat) => chat.id === selected.id) ?? selected);
  const [picked, setPicked] = useState<string[]>([]);
  // A selection only covers the exact data the owner saw, even during a live update.
  const options = level.skills.map((skill) => ({ name: skill.name, data: JSON.stringify(excerpt(skill)) }));
  const checked = new Set(picked);
  const chosen = options.filter(({ data }) => checked.has(data));
  const context = chosen.length ? t('chats.skills.data') + '\n[\n' + chosen.map(({ data }) => data).join(',\n') + '\n]' : '';
  if (loading && !current) return <p role="status">{t('app.app.loading')}</p>;
  if (!supportsSkills && !error) return <p role="status">{t('chats.skills.unsupported')}</p>;
  return <div class="skills-session" ref={panel}>
    {error && <p role="alert">{error} <button type="button" class="link" onClick={refresh}>{t('action_runs.retry')}</button></p>}
    {(history.length > 0 || current) && <label class="field">
      <span class="label">{t('chats.skills.history')}</span>
      <select class="select" disabled={pending} value={current?.id ?? ''}
        onChange={(event) => setSelected(history.find((chat) => chat.id === event.currentTarget.value))}>
        <option value="">{t('chats.skills.new')}</option>
        {history.map((chat) => <option key={chat.id} value={chat.id}>{[chat.title, chatStatus(s, chat)].filter(Boolean).join(' · ')}</option>)}
      </select>
    </label>}
    {current ? <ChatConversation key={current.id} s={s} chat={current} compact />
      : supportsSkills && (options.length === 0 ? <p>{t('chats.skills.empty')}</p> : <>
        <p>{t('chats.skills.hint')}</p>
        <fieldset disabled={pending}>
          <legend>{t('chats.skills.select')}</legend>
          <button type="button" class="link" onClick={() => setPicked(chosen.length ? [] : options.map((option) => option.data))}>
            {t(chosen.length ? 'chats.skills.clear' : 'chats.skills.all')}
          </button>
          <div class="skills-choices">
            {options.map(({ name, data }) => <label key={name}>
              <input type="checkbox" checked={checked.has(data)}
                onChange={(event) => setPicked(event.currentTarget.checked ? [...picked, data] : picked.filter((value) => value !== data))} />
              {name}
            </label>)}
          </div>
        </fieldset>
        {context && <details>
          <summary>{t('chats.skills.preview')}</summary>
          <pre>{context}</pre>
        </details>}
        <StudioSetup s={s} active pending={pending} onPending={setPending} close={close}
          opening={{ skillsLevel, context, initial: t('chats.skills.prompt'), title: t('chats.skills.name', { skill: chosen[0]?.name }) }}
          onCreated={(chat) => { focusCreated(chat); setSelected(chat); setPicked([]); }} />
      </>)}
  </div>;
}
