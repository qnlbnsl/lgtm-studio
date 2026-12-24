import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import { VoiceInputSchema, VoiceOutputSchema, type VoiceOutput, type VoiceStartSchema } from '@lgtm/api/voice_call';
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

// The provider events that Studio acts on. The rest stays on the page, and no audio is among them.
function relayed(data: unknown) {
  if (typeof data !== 'string') return undefined;
  const event = JSON.parse(data) as { type?: string; event?: { type?: string; item?: { type?: string } } };
  switch (event.type) {
    // Its copy of the session holds the instructions, which Studio wrote.
    case 'session.started': return JSON.stringify({ type: event.type });
    case 'error': case 'session.error': case 'session.closed': return JSON.stringify({ type: event.type });
    case 'session.input_transcript.delta': case 'session.output_transcript.delta': return data;
    case 'response.event':
      return event.event?.type === 'response.output_item.done' && event.event.item?.type === 'function_call' ? data : undefined;
    default: return undefined;
  }
}

// Candidates that are found after this time are left out of the offer.
const gatherLimit = 3000;
function gathered(peer: RTCPeerConnection) {
  if (peer.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise<void>(resolve => {
    const done = () => {
      window.clearTimeout(timer);
      peer.removeEventListener('icegatheringstatechange', check);
      resolve();
    };
    const check = () => { if (peer.iceGatheringState === 'complete') done(); };
    const timer = window.setTimeout(done, gatherLimit);
    peer.addEventListener('icegatheringstatechange', check);
  });
}

// One speaker of the call: the socket to Studio, which carries text, and the connection to the
// provider, which carries the audio.
type Line = { socket: WebSocket; peer: RTCPeerConnection; events: RTCDataChannel; sender: RTCRtpSender; sound: HTMLAudioElement; spoken?: AnalyserNode };

function hangUp(line: Line | undefined) {
  if (!line) return;
  const { socket, peer, events, sound } = line;
  socket.close();
  sound.srcObject = null;
  void line.sender.replaceTrack(null).catch(() => {});
  line.spoken?.disconnect();
  // The provider ends the session on this command. The connection closes shortly after it left.
  if (events.readyState === 'open') {
    events.send(JSON.stringify({ type: 'session.close' }));
    window.setTimeout(() => peer.close(), 500);
  } else peer.close();
}

// One microphone per call. A pending handoff cannot hear it until the incoming provider is ready.
// Late messages belong to the old line.
export class VoiceCall {
  private connection?: Line;
  private pending?: Line;
  private timeout?: number;
  private audio?: AudioContext;
  private stream?: MediaStream;
  // Two meters for the call bar: the owner's microphone and the lead's voice.
  private heard?: AnalyserNode;
  private samples = new Float32Array(512);
  private closed = false;
  private muted = false;
  get live() { return !!this.stream && !!this.connection; }

  constructor(private url: string, private signal: AbortSignal, private update: (event: VoiceOutput['payload']) => void) {
    signal.addEventListener('abort', this.close, { once: true });
    window.addEventListener('pagehide', this.close);
  }

  start(start: Start) {
    if (this.closed || this.pending) return;
    if (window.isSecureContext === false) return this.fail(t('voice.insecure'));
    try {
      const url = new URL(this.url + '/lgtm.v1.Voice/Call');
      if (!navigator.mediaDevices?.getUserMedia || typeof RTCPeerConnection === 'undefined' ||
          url.origin !== location.origin || this.signal.aborted) {
        this.fail(t('voice.unsupported'));
        return;
      }
      url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
      this.audio ??= new AudioContext();
      void this.audio.resume().catch(() => this.fail(t('voice.unsupported')));
      const peer = new RTCPeerConnection();
      const { sender } = peer.addTransceiver('audio', { direction: 'sendrecv' });
      const events = peer.createDataChannel('oai-events');
      const socket = new WebSocket(url);
      socket.binaryType = 'arraybuffer';
      const sound = new Audio();
      sound.autoplay = true;
      sound.muted = true;
      const line: Line = this.pending = { socket, peer, events, sender, sound };
      const fail = (text: string) => {
        if (this.pending === line && this.connection) {
          this.pending = undefined;
          window.clearTimeout(this.timeout);
          hangUp(line);
          this.update({ case: 'error', value: text });
        } else if (this.connection === line || this.pending === line) this.fail(text);
      };
      const lost = () => fail(t('voice.disconnected'));
      this.timeout = window.setTimeout(lost, 20000);
      peer.addEventListener('track', ({ track }) => {
        const voice = new MediaStream([track]);
        sound.srcObject = voice;
        void sound.play().catch(() => {});
        if (this.audio) {
          line.spoken = meter(this.audio);
          this.audio.createMediaStreamSource(voice).connect(line.spoken);
        }
      });
      peer.addEventListener('connectionstatechange', () => { if (peer.connectionState === 'failed') lost(); });
      events.addEventListener('close', lost);
      events.addEventListener('message', ({ data }) => {
        if (line !== this.pending && line !== this.connection) return;
        try {
          const value = relayed(data);
          if (value) write(socket, { case: 'providerEvent', value });
        } catch { lost(); }
      });
      socket.onclose = socket.onerror = lost;
      const opened = new Promise<void>(resolve => { socket.onopen = () => resolve(); });
      const offered = peer.createOffer().then(offer => peer.setLocalDescription(offer)).then(() => gathered(peer));
      void Promise.all([opened, offered]).then(() => {
        const offer = peer.localDescription?.sdp;
        if (!offer) return lost();
        if (this.pending === line) write(socket, { case: 'start', value: { ...start, offer } });
      }).catch(lost);
      socket.onmessage = e => {
        if (line !== this.pending && line !== this.connection) return;
        try {
          const event = fromBinary(VoiceOutputSchema, new Uint8Array(e.data)).payload;
          if (event.case === 'error') return fail(event.value);
          if (event.case === 'answer') {
            void peer.setRemoteDescription({ type: 'answer', sdp: event.value }).catch(lost);
          } else if (event.case === 'providerCommand') {
            if (events.readyState === 'open') events.send(event.value);
          } else if (event.case === 'ready' && line === this.pending) {
            window.clearTimeout(this.timeout);
            this.pending = undefined;
            const old = this.connection;
            this.connection = line;
            hangUp(old);
            sound.muted = false;
            const track = this.stream?.getAudioTracks()[0];
            if (track) void sender.replaceTrack(track).then(() => { if (line === this.connection) this.update(event); }).catch(lost);
            else void this.listen(line, event).catch(() => this.fail(t('voice.microphone_failed')));
          } else if (line === this.connection && (event.case === 'proposal' || event.case === 'caption')) this.update(event);
        } catch { lost(); }
      };
    } catch { this.fail(t('voice.unsupported')); }
  }

  private async listen(line: Line, ready: VoiceOutput['payload']) {
    const desktop = window.studioVoice;
    if (desktop) {
      const result = await desktop.requestMicrophone().catch(() => 'unavailable');
      if (result !== 'granted') {
        if (line !== this.connection) return;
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
      if (line !== this.connection) return;
      stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true } });
    } catch (error) {
      if (line !== this.connection) return;
      switch (error instanceof DOMException && error.name) {
        case 'NotAllowedError':
        case 'SecurityError': return this.fail(desktop ? t('voice.capture_blocked') : t('voice.denied'));
        case 'NotFoundError': return this.fail(t('voice.no_microphone'));
        default: return this.fail(t('voice.microphone_failed'));
      }
    } finally {
      void desktop?.finish().catch(() => {});
    }
    if (line !== this.connection) {
      stream.getTracks().forEach(track => track.stop());
      return;
    }
    this.stream = stream;
    for (const track of stream.getTracks()) track.addEventListener('ended', () => this.fail(t('voice.microphone_ended')));
    const [track] = stream.getAudioTracks();
    track!.enabled = !this.muted;
    await line.sender.replaceTrack(track!);
    if (line !== this.connection) return;
    this.heard = meter(this.audio!);
    this.audio!.createMediaStreamSource(stream).connect(this.heard);
    this.update(ready);
  }

  /** The loudness of the owner's microphone and of the lead's voice, each from 0 to 1. */
  levels() {
    return { owner: this.muted ? 0 : this.level(this.heard), lead: this.level(this.connection?.spoken) };
  }

  private level(node?: AnalyserNode) {
    if (!node) return 0;
    node.getFloatTimeDomainData(this.samples);
    let sum = 0;
    for (const v of this.samples) sum += v * v;
    return Math.min(1, Math.sqrt(sum / this.samples.length) * 4);
  }

  receipt(proposalId: string, accepted: boolean, questionItem = 0n) {
    if (this.connection) write(this.connection.socket, { case: 'receipt', value: { proposalId, accepted, questionItem } });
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
    if (connection) write(connection.socket, { case: 'end', value: true });
    this.stream?.getTracks().forEach(track => track.stop());
    hangUp(connection);
    hangUp(pending);
    this.heard?.disconnect();
    void this.audio?.close();
    this.audio = this.stream = this.heard = undefined;
  };
}

function meter(context: AudioContext) {
  const node = context.createAnalyser();
  node.fftSize = 512;
  return node;
}
