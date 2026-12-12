#include "IAVFramePlugin.h"

#include <chrono>
#include <cstdlib>
#include <cstring>
#include <deque>
#include <map>
#include <mutex>
#include <string>
#include <utility>
#include <vector>

namespace {
using Clock = std::chrono::steady_clock;

struct Speech {
    int rate = 0;
    int64_t started = 0;
    Clock::time_point lastVoice;
    size_t voiced = 0;
    int64_t lastVoiceMS = 0;
    uint64_t sequence = 0;
    std::vector<int16_t> samples;
};

struct Chunk {
    unsigned int uid;
    Speech speech;
    const char* reason = "quiet";
};

void appendLE(std::string& out, uint32_t n, int bytes) {
    for (int i = 0; i < bytes; ++i) out += static_cast<char>(n >> (8 * i));
}

std::string wav(const Speech& speech) {
    const auto bytes = static_cast<uint32_t>(speech.samples.size() * 2);
    std::string out;
    out.reserve(44 + bytes);
    out += "RIFF";
    appendLE(out, 36 + bytes, 4);
    out += "WAVEfmt ";
    appendLE(out, 16, 4);
    appendLE(out, 1, 2); // PCM
    appendLE(out, 1, 2); // mono
    appendLE(out, speech.rate, 4);
    appendLE(out, speech.rate * 2, 4);
    appendLE(out, 2, 2);
    appendLE(out, 16, 2);
    out += "data";
    appendLE(out, bytes, 4);
    for (int16_t sample : speech.samples) appendLE(out, static_cast<uint16_t>(sample), 2);
    return out;
}

std::string base64(const std::string& in) {
    constexpr char alphabet[] = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    std::string out;
    out.reserve((in.size() + 2) / 3 * 4);
    for (size_t i = 0; i < in.size(); i += 3) {
        unsigned n = static_cast<unsigned char>(in[i]) << 16;
        if (i + 1 < in.size()) n |= static_cast<unsigned char>(in[i + 1]) << 8;
        if (i + 2 < in.size()) n |= static_cast<unsigned char>(in[i + 2]);
        out += alphabet[(n >> 18) & 63];
        out += alphabet[(n >> 12) & 63];
        out += i + 1 < in.size() ? alphabet[(n >> 6) & 63] : '=';
        out += i + 2 < in.size() ? alphabet[n & 63] : '=';
    }
    return out;
}

class Transcript final : public IAVFramePlugin {
    static constexpr auto defaultQuiet = std::chrono::milliseconds(750);
    static constexpr auto fastQuiet = std::chrono::milliseconds(400);
    std::chrono::milliseconds quiet = defaultQuiet;
    std::mutex mutex;
    bool capturing = false;
    bool local = false;
    bool dropped = false;
    uint64_t sequence = 0;
    std::map<unsigned int, int64_t> latestVoice;
    std::map<unsigned int, Speech> active; // UID 0 is local input only.
    std::deque<Chunk> ready;
    std::string result; // Read synchronously by the SDK on the JS thread.

    void finish(unsigned int uid, const char* reason = "quiet") {
        auto entry = active.extract(uid);
        if (entry.empty()) return;
        auto& speech = entry.mapped();
        if (speech.voiced < static_cast<size_t>(speech.rate / 10)) return;
        if (ready.size() == 8) {
            ready.pop_front();
            dropped = true;
        }
        ready.push_back({uid, std::move(speech), reason});
    }

    void capture(unsigned int uid, AudioPluginFrame* frame) {
        if (!frame || !frame->buffer || frame->bytesPerSample != 2 ||
            (frame->channels != 1 && frame->channels != 2) ||
            frame->samplesPerSec < 8000 || frame->samplesPerSec > 48000 ||
            frame->samples <= 0 || frame->samples > frame->samplesPerSec / 10) return;
        std::lock_guard lock(mutex);
        if (!capturing || (uid == 0 && !local)) return;

        const auto* pcm = static_cast<const int16_t*>(frame->buffer);
        const int rate = frame->samplesPerSec;
        auto mono = [&](int i) {
            return frame->channels == 1 ? int(pcm[i]) : (int(pcm[2*i]) + pcm[2*i+1]) / 2;
        };
        int audible = 0;
        for (int i = 0; i < frame->samples; ++i) audible += std::abs(mono(i)) >= 160;
        const bool voiced = audible * 20 >= frame->samples;
        const auto now = Clock::now();
        auto it = active.find(uid);
        if (it != active.end() &&
            (it->second.rate != rate || now - it->second.lastVoice >= quiet ||
             it->second.samples.size() + frame->samples > static_cast<size_t>(6 * rate))) {
            finish(uid, it->second.rate != rate ? "format" : now - it->second.lastVoice >= quiet ? "quiet" : "length");
            it = active.end();
        }
        if (it == active.end()) {
            if (!voiced) return;
            if (active.size() == 16) {
                dropped = true;
                return;
            }
            const auto wall = std::chrono::system_clock::now().time_since_epoch();
            const auto ms = std::chrono::duration_cast<std::chrono::milliseconds>(wall).count();
            it = active.emplace(uid, Speech{rate, ms, now, 0, ms, ++sequence, {}}).first;
        }
        auto& speech = it->second;
        if (voiced) {
            speech.lastVoice = now;
            speech.lastVoiceMS = std::chrono::duration_cast<std::chrono::milliseconds>(
                std::chrono::system_clock::now().time_since_epoch()).count();
            if (latestVoice.size() < 16 || latestVoice.count(uid)) latestVoice[uid] = speech.lastVoiceMS;
            speech.voiced += frame->samples;
        }
        for (int i = 0; i < frame->samples; ++i) speech.samples.push_back(static_cast<int16_t>(mono(i)));
    }

public:
    int load(const char*) override { return 0; }
    int unLoad() override { return 0; }
    int enable() override { return 0; }
    int disable() override { return setParameter("off"); }
    int release() override { delete this; return 0; }

    int setParameter(const char* param) override {
        std::lock_guard lock(mutex);
        const bool fast = !std::strcmp(param, "on:fast");
        if (!std::strcmp(param, "off") || !std::strcmp(param, "on") || fast) {
            quiet = fast ? fastQuiet : defaultQuiet;
            active.clear();
            latestVoice.clear();
            sequence = 0;
            ready.clear();
            dropped = false;
            capturing = std::strcmp(param, "off") != 0;
            local = false;
        } else if (!std::strcmp(param, "local:on")) {
            local = capturing;
        } else if (!std::strcmp(param, "local:off")) {
            finish(0, "disabled");
            latestVoice.erase(0);
            local = false;
        } else {
            return -1;
        }
        return 0;
    }

    const char* getParameter(const char* key) override {
        if (!std::strcmp(key, "activity")) {
            std::lock_guard lock(mutex);
            result = "[";
            for (const auto& [uid, at] : latestVoice) {
                if (result.size() > 1) result += ",";
                result += "{\"uid\":" + std::to_string(uid) + ",\"last_voice_ms\":" + std::to_string(at) + "}";
            }
            latestVoice.clear();
            result += "]";
            return result.c_str();
        }
        if (std::strcmp(key, "drain")) return "";
        Chunk chunk{};
        {
            std::lock_guard lock(mutex);
            const auto now = Clock::now();
            for (auto it = active.begin(); it != active.end();) {
                const auto current = it++;
                if (now - current->second.lastVoice >= quiet) finish(current->first);
            }
            if (std::exchange(dropped, false)) return "{\"gap\":true}";
            if (ready.empty()) return "";
            chunk = std::move(ready.front());
            ready.pop_front();
        }
        result = "{\"uid\":" + std::to_string(chunk.uid) +
            ",\"started_ms\":" + std::to_string(chunk.speech.started) +
            ",\"last_voice_ms\":" + std::to_string(chunk.speech.lastVoiceMS) +
            ",\"segment_sequence\":" + std::to_string(chunk.speech.sequence) +
            ",\"end_reason\":\"" + chunk.reason + "\"" +
            ",\"data\":\"" + base64(wav(chunk.speech)) + "\"}";
        return result.c_str();
    }

    bool onPluginCaptureVideoFrame(VideoPluginFrame*) override { return true; }
    bool onPluginRenderVideoFrame(unsigned int, VideoPluginFrame*) override { return true; }
    bool onPluginPlaybackAudioFrame(AudioPluginFrame*) override { return true; }
    bool onPluginMixedAudioFrame(AudioPluginFrame*) override { return true; }
    bool onPluginRecordAudioFrame(AudioPluginFrame* frame) override {
        capture(0, frame);
        return true;
    }
    bool onPluginPlaybackAudioFrameBeforeMixing(unsigned int uid, AudioPluginFrame* frame) override {
        if (uid != 0) capture(uid, frame);
        return true;
    }
};
}

extern "C" IAVFramePlugin* createAVFramePlugin() { return new Transcript; }
