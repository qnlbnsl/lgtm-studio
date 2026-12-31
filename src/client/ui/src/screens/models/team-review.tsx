import { useState } from 'preact/hooks';
import { ThreadItemKind } from '@lgtm/api/agents';
import type { Chat } from '@lgtm/api/chats';
import { ModelCapability, type TeamModelProfile } from '@lgtm/api/model_defaults';
import { openThreadView } from '../../server/agent-thread';
import { chatsOffered } from '../../server/chats';
import { modelScope, useModelDefaults } from '../../server/model-defaults';
import { settingsOffered } from '../../server/settings';
import type { State } from '../../types';
import { t } from '../../texts';
import { Dialog } from '../../ui';
import { StudioSetup } from '../global-chat';
import { ChatConversation } from '../scoped-chat';
import { harnessName } from './projection';
import { capabilities, suggestedCapabilities } from './team-capabilities';
import '../../css/team-review.css';

type Model = ReturnType<typeof useModelDefaults>;

export function HomeModelReview({ s }: { s: State }) {
  return settingsOffered() ? <HomeReviewFeed s={s} /> : null;
}

function HomeReviewFeed({ s }: { s: State }) {
  const model = useModelDefaults(modelScope());
  return <TeamReview s={s} model={model} home />;
}

export function TeamReview({ s, model, home }: { s: State; model: Model; home?: boolean }) {
  const [selected, select] = useState<TeamModelProfile>();
  const profiles = model.latest?.teamModels ?? [];
  const pending = profiles.filter((p) => !p.revision && p.available);
  const visible = home ? pending : profiles;
  if (!visible.length && !selected) return null;
  const label = pending.length === 1 ? t('models.team_review.team_review.review_1_new_model') : t('models.team_review.team_review.review_pending_new_models', { pending: pending.length });
  return <>
    {visible.length > 0 && <button class={home ? 'btn team-review-home' : 'btn'} type="button"
      onClick={() => select(visible[0])}>{home ? label : t('models.team_review.team_review.team_models')}</button>}
    {selected && <ReviewDialog key={selected.harness + '/' + selected.modelId} s={s} profile={selected} profiles={visible}
      model={model} select={select} close={() => select(undefined)} />}
  </>;
}

function ReviewDialog({ s, profile: p, profiles, model, select, close }: {
  s: State; profile: TeamModelProfile; profiles: TeamModelProfile[]; model: Model;
  select: (p: TeamModelProfile) => void; close: () => void;
}) {
  const [tags, setTags] = useState<ModelCapability[]>(p.capabilities);
  const [imageInput, setImageInput] = useState(p.imageInput);
  const [windowSize, setWindowSize] = useState(p.contextWindow ? String(p.contextWindow) : '');
  const contextWindow = Number(windowSize);
  const invalid = !!windowSize && (!Number.isInteger(contextWindow) || contextWindow < 1024 || contextWindow > 10000000);
  const [vendor, setVendor] = useState(p.vendor);
  const [showChat, setShowChat] = useState(false);
  const [chat, setChat] = useState<Chat>();
  const [sending, setSending] = useState(false);
  const [note, setNote] = useState('');
  const current = profiles.find((x) => x.harness === p.harness && x.modelId === p.modelId);
  const changed = !current || current.revision !== p.revision || current.available !== p.available;
  const title = p.label || p.modelId;
  const blocked = model.saving || sending || !!model.pending || !!model.edits.length || changed;
  const submit = async (capabilities: ModelCapability[]) => {
    if (!blocked && await model.save(false, false, { ...p, vendor: vendor.trim(), contextWindow, capabilities,
      imageInput: imageInput && capabilities.includes(ModelCapability.REVIEWS) })) close();
  };
  const suggest = () => {
    const last = chat && openThreadView(chat.agentId)?.items.findLast((i) => i.kind === ThreadItemKind.AGENT || i.kind === ThreadItemKind.USER);
    const result = last?.kind === ThreadItemKind.AGENT && last.content.case === 'text' && suggestedCapabilities(last.content.value);
    if (!result) {
      setNote(t('models.team_review.review_dialog.ask_for_a_final_line_like'));
      return;
    }
    setTags(result);
    setShowChat(false);
    setNote(t('models.team_review.review_dialog.check_the_proposed_jobs_before_saving'));
  };
  const dismiss = () => { if (!sending && !model.saving) close(); };
  return <Dialog title={showChat ? t('models.team_review.review_dialog.discuss_capabilities') : t('models.team_review.review_dialog.team_capabilities')} size="team-review-dialog" onClose={dismiss}
    foot={showChat ? <>
      <button type="button" class="btn" disabled={sending} onClick={() => { setShowChat(false); setNote(''); }}>{t('models.team_review.review_dialog.back_to_checklist')}</button>
      {chat && <button type="button" class="btn primary" onClick={suggest}>{t('models.team_review.review_dialog.use_suggestion')}</button>}
    </> : <>
      {!!p.revision && <button type="button" class="btn" disabled={blocked} onClick={() => void submit([])}>{t('models.team_review.review_dialog.remove_team_access')}</button>}
      <button type="button" class="btn" onClick={dismiss}>{t('models.team_review.review_dialog.cancel')}</button>
      <button type="button" class="btn primary" disabled={blocked || invalid || !p.available || !tags.length || !/^[a-z0-9][a-z0-9._-]{0,63}$/i.test(vendor.trim())}
        onClick={() => void submit(tags)}>{t('models.team_review.review_dialog.save_capabilities')}</button>
    </>}>
    <div class="team-review-body">
      {showChat ? <>
        <strong>{title} · {harnessName(p.harness)}</strong>
        {chat ? <ChatConversation s={s} chat={chat} compact /> : <>
          <p>{t('models.team_review.review_dialog.choose_a_signed_in_assistant_and')}</p>
          <div class="studio-new"><StudioSetup s={s} active pending={sending} onPending={setSending} onCreated={setChat} close={dismiss}
            opening={{ title: (t('models.team_review.review_dialog.capabilities_for_title', { title })).slice(0, 90), skillsLevel: '', initial: '',
              context: t('models.team_review.review_dialog.help_me_choose_the_minimum_team', { model_data: JSON.stringify({ harness: p.harness, model: p.modelId, efforts: p.efforts }), capability_keys: capabilities.map(([, key, name]) => key + ' = ' + name).join(', ') }) }} /></div>
        </>}
      </> : <>
        <label class="field"><span class="label">{t('models.team_review.review_dialog.model')}</span><select class="select" aria-label={t('models.team_review.review_dialog.model')} value={current ? profiles.indexOf(current) : -1}
          onChange={(e) => select(profiles[Number(e.currentTarget.value)]!)}>
          {profiles.map((item, i) => <option value={i}>{harnessName(item.harness)} · {item.label || item.modelId}{item.label && item.label !== item.modelId ? ' (' + item.modelId + ')' : ''}</option>)}
        </select></label>
        <span class="muted">{[p.modelId, p.efforts.join(', '), !p.available && t('models.team.offline')].filter(Boolean).join(' · ')}</span>
        <p>{t('models.team_review.review_dialog.choose_the_jobs_this_model_can')}</p>
        {chatsOffered() && <button type="button" class="btn" onClick={() => { setShowChat(true); setNote(''); }}>{chat ? t('models.team_review.review_dialog.continue_discussion') : t('models.team_review.review_dialog.discuss_in_chat')}</button>}
        <label class="field"><span class="label">{t('models.team_review.review_dialog.model_provider')}</span><input class="input" value={vendor} disabled={!!p.vendor} maxLength={64}
          placeholder={t('models.team_review.review_dialog.provider_name_e_g_anthropic')} onInput={(e) => setVendor(e.currentTarget.value)} /></label>
        {p.harness === 'opencode' && <label class="field"><span class="label">{t('harnesses.local.window')}</span>
          <input class="input" type="number" min={1024} max={10000000} value={windowSize} placeholder={t('harnesses.local.auto')}
            aria-invalid={invalid} onInput={(e) => setWindowSize(e.currentTarget.value)} /></label>}
        <div class="team-review-tags">{capabilities.map(([tag,, name]) => <label key={tag}>
          <input type="checkbox" checked={tags.includes(tag)} onChange={(e) => setTags(e.currentTarget.checked ? [...tags, tag] : tags.filter((t) => t !== tag))} /> {name}
        </label>)}</div>
        {tags.includes(ModelCapability.REVIEWS) && <label>
          <input type="checkbox" checked={imageInput} onChange={(e) => setImageInput(e.currentTarget.checked)} />
          {' '}{t('models.team_review.review_dialog.image_input')}
        </label>}
        {changed && <p role="alert">{t('models.team_review.review_dialog.the_model_changed_close_and_reopen')}</p>}
        {(model.pending || !!model.edits.length) && <p role="alert">{t('models.team_review.review_dialog.finish_the_pending_changes_in_models')}</p>}
        {model.error && <p role="alert">{model.error}</p>}
      </>}
      {note && <p role="status">{note}</p>}
    </div>
  </Dialog>;
}
