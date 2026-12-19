import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import { VoiceInputSchema, VoiceOutputSchema, type VoiceOutput, type VoiceStartSchema } from '@lgtm/api/voice_call';
import captureModule from './voice-capture.js?url&no-inline';
import { t } from '../texts';

declare global {
  interface Window {
    studioVoice?: { requestMicrophone(): Promise<string>; finish(): Promise<void> };
  }
}

type Start = MessageInitShape<typeof VoiceStartSchema>;
type Input = MessageInitShape<typeof VoiceInputSchema>['payload'];
function write(socket: WebSocket, payload: Input) {
  if (socket.readyState === WebSocket.OPEN) socket.send(toBinary(VoiceInputSchema, create(VoiceInputSchema, { payload })));
}

// One audio device pair per call. A pending handoff cannot hear the microphone
// until the incoming provider is ready. Late messages belong to the old socket.
export class VoiceCall {
  private connection?: WebSocket;
  private pending?: WebSocket;
  private timeout?: number;
  private audio?: AudioContext;
  private capture?: AudioWorkletNode;
  private stream?: MediaStream;
  private playing = new Set<AudioBufferSourceNode>();
  // Two meters for the call bar: the owner's microphone and the lead's voice.
  private heard?: AnalyserNode;
  private spoken?: AnalyserNode;
  private samples = new Float32Array(512);
  private next = 0;
  private closed = false;
  private muted = false;
  get live() { return !!this.capture && !!this.connection; }

  constructor(private url: string, private signal: AbortSignal, private update: (event: VoiceOutput['payload']) => void) {
    signal.addEventListener('abort', this.close, { once: true });
    window.addEventListener('pagehide', this.close);
  }

  start(start: Start) {
    if (this.closed || this.pending) return;
    if (window.isSecureContext === false) return this.fail(t('voice.insecure'));
    try {
      const url = new URL(this.url + '/lgtm.v1.Voice/Call');
      if (!navigator.mediaDevices?.getUserMedia || url.origin !== location.origin || this.signal.aborted) {
        this.fail(t('voice.unsupported'));
        return;
      }
      url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
      this.audio ??= new AudioContext({ sampleRate: 24000 });
      void this.audio.resume().catch(() => this.fail(t('voice.unsupported')));
      const socket = this.pending = new WebSocket(url);
      socket.binaryType = 'arraybuffer';
      socket.onopen = () => { if (this.pending === socket) write(socket, { case: 'start', value: start }); };
      const fail = (text: string) => {
        if (this.pending === socket && this.connection) {
          this.pending = undefined;
          window.clearTimeout(this.timeout);
          socket.close();
          this.update({ case: 'error', value: text });
        } else if (this.connection === socket || this.pending === socket) this.fail(text);
      };
      this.timeout = window.setTimeout(() => fail(t('voice.disconnected')), 20000);
      socket.onclose = socket.onerror = () => fail(t('voice.disconnected'));
      socket.onmessage = e => {
        if (socket !== this.pending && socket !== this.connection) return;
        try {
          const event = fromBinary(VoiceOutputSchema, new Uint8Array(e.data)).payload;
          if (event.case === 'error') return fail(event.value);
          if (event.case === 'ready' && socket === this.pending) {
            window.clearTimeout(this.timeout);
            this.pending = undefined;
            const old = this.connection;
            this.connection = socket;
            this.interrupt();
            old?.close();
            if (this.live) this.update(event);
            else void this.listen(socket, event).catch(() => this.fail(t('voice.processor_failed')));
          } else if (socket === this.connection) {
            if (event.case === 'audio') this.play(event.value);
            else if (event.case === 'interrupt') this.interrupt();
            else if (event.case === 'proposal' || event.case === 'caption') this.update(event);
          }
        } catch { fail(t('voice.disconnected')); }
      };
    } catch { this.fail(t('voice.unsupported')); }
  }

  private async listen(socket: WebSocket, ready: VoiceOutput['payload']) {
    const context = this.audio!;
    await context.audioWorklet.addModule(captureModule);
    if (socket !== this.connection) return;
    const desktop = window.studioVoice;
    if (desktop) {
      const result = await desktop.requestMicrophone().catch(() => 'unavailable');
      if (result !== 'granted') {
        if (socket !== this.connection) return;
        switch (result) {
          case 'focus': return this.fail(t('voice.focus'));
          case 'canceled': return this.fail(t('voice.canceled'));
          case 'denied': return this.fail(t('voice.mac_denied'));
          case 'restricted': return this.fail(t('voice.mac_restricted'));
          default: return this.fail(t('voice.permission_failed'));
        }
      }
    }
    let stream: MediaStream;
    try {
      if (socket !== this.connection) return;
      stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true } });
    } catch (error) {
      if (socket !== this.connection) return;
      switch (error instanceof DOMException && error.name) {
        case 'NotAllowedError':
        case 'SecurityError': return this.fail(desktop ? t('voice.capture_blocked') : t('voice.denied'));
        case 'NotFoundError': return this.fail(t('voice.no_microphone'));
        default: return this.fail(t('voice.microphone_failed'));
      }
    } finally {
      void desktop?.finish().catch(() => {});
    }
    if (socket !== this.connection) {
      stream.getTracks().forEach(track => track.stop());
      return;
    }
    this.stream = stream;
    for (const track of stream.getTracks()) track.addEventListener('ended', () => this.fail(t('voice.microphone_ended')));
    const capture = this.capture = new AudioWorkletNode(context, 'studio-voice');
    capture.port.onmessage = ({ data }: MessageEvent<ArrayBuffer>) => {
      const current = this.connection;
      if (!current || this.muted || this.pending || current.bufferedAmount > 24000) return;
      write(current, { case: 'audio', value: new Uint8Array(data) });
    };
    const source = context.createMediaStreamSource(stream);
    source.connect(capture);
    this.heard = meter(context);
    source.connect(this.heard);
    capture.connect(context.destination);
    this.update(ready);
  }

  private play(bytes: Uint8Array) {
    const context = this.audio!;
    if (!bytes.length || bytes.length % 2 || bytes.length > 480000 || this.next - context.currentTime > 30) {
      return this.fail(t('voice.disconnected'));
    }
    const source = context.createBufferSource();
    const buffer = context.createBuffer(1, bytes.length / 2, 24000);
    const samples = buffer.getChannelData(0);
    const data = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    for (let i = 0; i < samples.length; i++) samples[i] = data.getInt16(i * 2, true) / 32768;
    source.buffer = buffer;
    if (!this.spoken) {
      this.spoken = meter(context);
      this.spoken.connect(context.destination);
    }
    source.connect(this.spoken);
    this.playing.add(source);
    source.onended = () => this.playing.delete(source);
    const when = Math.max(context.currentTime, this.next);
    source.start(when);
    this.next = when + buffer.duration;
  }

  private interrupt() {
    for (const source of this.playing) source.stop();
    this.playing.clear();
    this.next = 0;
  }

  /** The loudness of the owner's microphone and of the lead's voice, each from 0 to 1. */
  levels() {
    return { owner: this.muted ? 0 : this.level(this.heard), lead: this.playing.size ? this.level(this.spoken) : 0 };
  }

  private level(node?: AnalyserNode) {
    if (!node) return 0;
    node.getFloatTimeDomainData(this.samples);
    let sum = 0;
    for (const v of this.samples) sum += v * v;
    return Math.min(1, Math.sqrt(sum / this.samples.length) * 4);
  }

  receipt(proposalId: string, accepted: boolean, questionItem = 0n) {
    if (this.connection) write(this.connection, { case: 'receipt', value: { proposalId, accepted, questionItem } });
  }

  mute(value: boolean) {
    this.muted = value;
    this.stream?.getTracks().forEach(track => { track.enabled = !value; });
  }

  private fail(reason: string) {
    if (this.closed) return;
    this.close();
    this.update({ case: 'error', value: reason });
  }

  close = () => {
    this.closed = true;
    this.signal.removeEventListener('abort', this.close);
    window.removeEventListener('pagehide', this.close);
    window.clearTimeout(this.timeout);
    const { connection, pending } = this;
    this.connection = this.pending = undefined;
    if (connection) write(connection, { case: 'end', value: true });
    connection?.close();
    pending?.close();
    this.heard?.disconnect();
    this.spoken?.disconnect();
    this.heard = this.spoken = undefined;
    this.capture?.port.close();
    this.capture?.disconnect();
    this.stream?.getTracks().forEach(track => track.stop());
    this.interrupt();
    void this.audio?.close();
    this.audio = this.stream = this.capture = undefined;
  };
}

function meter(context: AudioContext) {
  const node = context.createAnalyser();
  node.fftSize = 512;
  return node;
}
