#include "IAVFramePlugin.h"
#include <array>
#include <cassert>
#include <chrono>
#include <string>
#include <thread>

int main() {
    auto* plugin = createAVFramePlugin();
    std::array<int16_t, 320> a, b, local, silence{};
    a.fill(900);
    b.fill(-900);
    local.fill(1800);
    const auto original = a;
    auto frame = [](auto& samples) {
        return AudioPluginFrame{0, 160, 2, 2, 16000, samples.data(), 0, 0};
    };
    auto af = frame(a), bf = frame(b), lf = frame(local), sf = frame(silence);
    auto send = [&](int count) {
        for (int i = 0; i < count; ++i) {
            assert(plugin->onPluginPlaybackAudioFrameBeforeMixing(10, &af));
            assert(plugin->onPluginPlaybackAudioFrameBeforeMixing(20, &bf));
            assert(plugin->onPluginRecordAudioFrame(&lf));
            assert(plugin->onPluginPlaybackAudioFrameBeforeMixing(30, &sf));
            assert(plugin->onPluginMixedAudioFrame(&af));
        }
    };
    auto drain = [&] { return std::string(plugin->getParameter("drain")); };
    send(20);
    assert(drain().empty());

    assert(plugin->setParameter("on") == 0);
    send(20);
    const std::string activity = plugin->getParameter("activity");
    assert(activity.find("\"last_voice_ms\":") != std::string::npos);
    assert(activity.find("\"uid\":10") != std::string::npos);
    assert(std::string(plugin->getParameter("activity")) == "[]");
    assert(plugin->setParameter("local:on") == 0);
    for (int i = 0; i < 20; ++i) plugin->onPluginRecordAudioFrame(&lf);
    assert(plugin->setParameter("local:off") == 0);
    auto localChunk = drain();
    assert(localChunk.find("\"uid\":0,") != std::string::npos);
    assert(localChunk.find("UklGR") != std::string::npos); // RIFF in base64
    assert(drain().empty());
    std::this_thread::sleep_for(std::chrono::milliseconds(800));
    auto first = drain(), second = drain();
    assert(first.find("\"uid\":10,") != std::string::npos);
    assert(first.find("\"end_reason\":\"quiet\"") != std::string::npos);
    assert(first.find("\"segment_sequence\":1") != std::string::npos);
    assert(second.find("\"uid\":20,") != std::string::npos);
    assert(first.substr(first.find("\"data\"")) != second.substr(second.find("\"data\"")));
    assert(drain().empty());
    assert(a == original);

    // Continuous overlapping audio splits at the same bounded length per UID.
    send(601);
    for (int i = 0; i < 2; ++i) {
        auto chunk = drain();
        assert(!chunk.empty() && chunk.size() < 800000);
        assert(chunk.find("\"end_reason\":\"length\"") != std::string::npos);
    }
    send(100);
    assert(plugin->setParameter("off") == 0);
    assert(drain().empty());
    assert(plugin->setParameter("on:fast") == 0);
    send(20);
    assert(drain().empty());
    std::this_thread::sleep_for(std::chrono::milliseconds(500));
    assert(drain().find("\"end_reason\":\"quiet\"") != std::string::npos);
    plugin->release();
}
