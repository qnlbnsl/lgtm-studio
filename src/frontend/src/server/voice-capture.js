// Studio's audio context resamples the input to 24 kHz. Send 20 ms per frame.
class VoiceCapture extends AudioWorkletProcessor {
  samples = new DataView(new ArrayBuffer(960));
  offset = 0;
  process(inputs) {
    const channel = inputs[0]?.[0];
    if (!channel) return true;
    for (const sample of channel) {
      this.samples.setInt16(this.offset, Math.max(-32768, Math.min(32767, Math.round(sample * 32768))), true);
      this.offset += 2;
      if (this.offset === this.samples.byteLength) {
        this.port.postMessage(this.samples.buffer, [this.samples.buffer]);
        this.samples = new DataView(new ArrayBuffer(960));
        this.offset = 0;
      }
    }
    return true;
  }
}
registerProcessor('studio-voice', VoiceCapture);
