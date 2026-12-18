// Offline, deterministic studio renders for desktop/src/product.rs.
// Units are normalized per family. Projection is orthographic, +Y up, +Z facing the camera.
// Regeneration and asset layout are documented in docs/auricle-v2/PRODUCT.md.
#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <stdexcept>
#include <string>
#include <utility>
#include <vector>
#include <webp/encode.h>

using std::abs;
using std::max;
using std::min;

struct V {
    float x, y, z;
    V operator+(V b) const { return {x + b.x, y + b.y, z + b.z}; }
    V operator-(V b) const { return {x - b.x, y - b.y, z - b.z}; }
    V operator*(float t) const { return {x * t, y * t, z * t}; }
};

float dot(V a, V b) { return a.x * b.x + a.y * b.y + a.z * b.z; }
float norm(V a) { return sqrtf(dot(a, a)); }
float len(float a, float b) { return sqrtf(a * a + b * b); }
V unit(V a) { return a * (1.0f / max(norm(a), 0.00001f)); }
float sat(float a) { return std::clamp(a, 0.f, 1.f); }
float sq(float a) { return a * a; }
float smooth(float a, float b, float x) {
    float u = sat((x - a) / (b - a));
    return sq(u) * (3 - 2 * u);
}
float blend(float a, float b, float k) {
    return min(a, b) - sq(max(k - abs(a - b), 0.f)) / (4 * k);
}
float cut(float a, float b, float k) { return -blend(-a, b, k); }
float box2(float x, float y) { return len(max(0.f, x), max(0.f, y)) + min(0.f, max(x, y)); }
float oval(V p, float x, float y, float z) {
    return (sqrtf(sq(p.x / x) + sq(p.y / y) + sq(p.z / z)) - 1) * min({x, y, z});
}

struct Rotation {
    float c, s;
    explicit Rotation(float rad) : c(cosf(rad)), s(sinf(rad)) {}
    void apply(float &a, float &b) const {
        float u = a;
        a = c * u - s * b;
        b = s * u + c * b;
    }
};

enum class Part { Base, Lid, Ear, Headphones };
enum class Shape { Pro3, Pro, Classic, Open3, Open };

// Keep seat centres and tile sizes in sync with Layout in product.rs.
// Angles are in radians, measured in the inverse (world-to-object) transform.
struct Turn {
    float dock, yaw, pitch, tilt;
};
constexpr Turn longStem{0.75f, -3.23f, 0.327f, -0.133f};
constexpr Turn shortStem{-0.12f, 0.56f, 0.235f, -0.48f};
constexpr Turn proStem{-0.20f, 0.84f, 0.10f, -0.34f};

struct Profile {
    Shape shape;
    const char *prefix;
    float halfWidth, seatX;
    V head;

    int tile() const { return shape == Shape::Classic ? 44 : 36; }
    Turn turn() const {
        switch (shape) {
        case Shape::Classic: return longStem;
        case Shape::Open:
        case Shape::Open3: return shortStem;
        default: return proStem;
        }
    }
    float slope() const { return shape == Shape::Classic ? -0.1f : 0.46f; }
};
constexpr Profile profiles[] = {
    {Shape::Pro3, "", 31.1f, 16.95f, {10.32f, 8.08f, 9.50f}},
    {Shape::Pro, "pro-", 30.3f, 16.4f, {10.06f, 7.64f, 9.15f}},
    {Shape::Classic, "classic-", 19.8f, 9.40f, {8.33f, 7.5f, 7.09f}},
    {Shape::Open3, "open3-", 27.6f, 14.1f, {10.55f, 8.53f, 9.3f}},
    {Shape::Open, "open-", 25.8f, 13.0f, {10.11f, 8.03f, 8.86f}},
};
constexpr float seatY = 4.4f;

// The cups share a single head coordinate system. Pivot each baffle inwards
// about its arm, then turn the complete headset towards the camera.
struct Headset {
    enum Material { Aluminium, Knit, Canopy, Steel, Band, Gasket, Driver, Crown, Port };
    using Hit = std::pair<float, Material>;
    static constexpr float pivotX = 20.02f;
    static constexpr float pivotY = -2.76f;
    static constexpr float lean = 0.495f;

    // A cross section between an oval and a continuous-corner rectangle.
    static float contour(float y, float z) {
        float a = abs(y / 12.57f), b = abs(z / 9.69f);
        return powf(a * a * sqrtf(a) + b * b * sqrtf(b), 0.4f);
    }

    static V cup(V p) {
        V q{abs(p.x) - pivotX, p.y - pivotY, p.z};
        Rotation(lean).apply(q.x, q.y);
        return q + V{2.55f, 12.48f, 0};
    }

    static Hit frame(V p) {
        // Unwrap the arch onto a plane. A U-shaped fork joins the two
        // edge rails into one round shank at each end of the knit canopy.
        float x = abs(p.x);
        float y = max(0.f, p.y + 1.4f) * 0.91f;
        float radial = len(x, y);
        float arch = radial - 20.08f;
        float t = 21.8f * (y / max(0.01f, radial) - 0.522f);
        float fork = len(p.z, min(0.f, t - 3.32f)) - 4.26f;
        float rail = len(arch, fork) - 0.79f;
        float shank =
            len(len(arch, p.z), max(0.f, t + 1.24f)) - 1.26f + 0.38f * smooth(-2.8f, -0.88f, t);
        float band = max(blend(rail, shank, 1.46f), 0.51f - p.y);
        float sag = (3.3f - 0.182f * sq(p.z)) * smooth(-1.f, 9.5f, t);
        float mesh = max(fork, (abs(arch + sag) - 0.11f) * 0.62f);
        float arm = len(x - pivotX, p.z);
        float rod = max(arm - 0.68f, abs(p.y + 1.46f) - 1.93f);
        float collar = max(arm - 1.24f, abs(p.y - 0.14f) - 0.34f);
        return min({Hit{band * 0.86f, Band}, {mesh, Canopy}, {min(rod, collar), Steel}});
    }

    static Hit sample(V p) {
        Hit result = frame(p);
        V q = cup(p);
        float rho = contour(q.y, q.z);
        // A gently domed back rolls into the narrow machined rim.
        float width = 5.96f - 1.57f * sq(min(1.f, rho));
        float edge = (rho - 1.f) * 9.69f;
        float r = (width - 0.12f) * 0.5f;
        float shell = box2(abs(q.x - r - 0.12f), edge + r) - r;
        float seam = max(edge + 2.01f, abs(q.x) - 0.19f);
        float pad = len((q.x + 2.31f) * 0.93f, edge + 2.47f) - 2.19f;
        float driver = max(edge + 3.2f, abs(q.x + 0.28f) - 0.32f);
        result =
            min({result, {shell * 0.9f, Aluminium}, {seam, Gasket}, {pad, Knit}, {driver, Driver}});
        // Slim vent by the suspension and a pair of slits on the lower edge.
        float port = len(max(0.f, abs(q.y - 9.6f) - 0.32f), q.x - 2.45f) - 0.12f;
        if (q.y < -7.5f) {
            float longSlit = len(max(0.f, abs(q.z - 4.33f) - 1.1f), q.x - 1.42f) - 0.081f;
            float shortSlit = len(max(0.f, abs(q.z - 2.35f) - 0.30f), q.x - 1.42f) - 0.074f;
            port = min({longSlit, shortSlit, len(q.z + 2.16f, q.x - 1.42f) - 0.165f});
        }
        if (result.second == Aluminium && port < 0.f)
            result.second = Port;

        float socket = max(len(abs(p.x) - pivotX, p.z) - 0.93f, abs(q.y - 12.30f) - 0.18f);
        result = min(result, Hit{socket, Gasket});
        if (p.x > 0) {
            // The crown and the listening mode button share the right cup.
            V b = q;
            Rotation(-0.38f).apply(b.y, b.z);
            float knob = len(b.x - 2.42f, b.z);
            float cap = box2(knob - 1.19f, abs(b.y - 12.22f) - 0.34f) - 0.10f;
            float axle = max(knob - 0.84f, abs(b.y - 11.28f) - 0.52f);
            b = q;
            Rotation(0.38f).apply(b.y, b.z);
            float button = len(b.x - 3.05f, max(0.f, abs(b.z) - 0.91f)) - 0.45f;
            button = max(button, abs(b.y - 11.64f) - 0.34f);
            result = min({result, {cap, Crown}, {axle, Gasket}, {button, Aluminium}});
        }
        return result;
    }

    static float finish(V p, Material material, V n, V refl, float facing, float ao, float spec) {
        switch (material) {
        case Aluminium: {
            // A broad white fill to camera right, a narrow softbox along
            // the rim and a darker bounce along the bottom of each shell.
            float light = dot(n, unit({0.92f, 0.57f, 0.32f}));
            float strip = smooth(0.415f, 0.f, abs(n.x + 0.50f)) * smooth(-0.83f, 0.07f, n.y);
            float level = 0.57f + 0.36f * light + 0.15f * n.y;
            // The near side of a large strip light is brighter across the
            // convex outer panel than along the cushion seam.
            V q = cup(p);
            float panel =
                smooth(0.03f, 0.40f, n.x) * smooth(9.f, -6.7f, q.z) * smooth(0.f, 3.5f, q.x);
            level += 0.36f * panel * smooth(-1.26f, -0.48f, n.y) * smooth(0.84f, -0.32f, n.y);
            level += 0.45f * strip + 0.027f * spec + 0.165f * sq(1.f - facing);
            level += 0.455f * smooth(-0.44f, -0.95f, n.x);
            level *= 0.56f + 0.44f * ao;
            return min(level, 0.79f) + 0.21f * (1.f - expf(-4.76f * max(0.f, level - 0.79f)));
        }
        case Canopy:
        case Knit:
        case Driver: {
            V q = cup(p);
            float t = atan2f(q.y, q.z) * 9.f;
            float s = atan2f(q.x + 2.31f, (contour(q.y, q.z) - 1.f) * 9.69f + 2.47f) * 2.27f;
            if (material == Canopy) {
                s = atan2f(p.y + 1.4f, p.x) * 20.08f;
                t = p.z;
            } else if (material == Driver) {
                s = q.y;
                t = q.z;
            }
            // Filter the knit at glancing angles and break up the regular
            // pattern so it does not form moiré at small desktop sizes.
            float weave = sinf(s * 23.f + t * 6.f) * sinf(t * 24.f - s * 5.f);
            float stitch = weave * smooth(0.15f, 0.84f, facing) *
                           (0.43f + 0.27f * sinf(13.f * s - 8.f * t));
            if (material == Driver)
                return (0.535f - 0.046f * q.y + 0.027f * q.z + 0.24f * stitch) *
                       (0.56f + 0.44f * ao);
            float key = dot(n, unit({-0.15f, 0.78f, 0.47f}));
            float level = 0.82f + 0.21f * key + 0.08f * sq(1.f - facing);
            if (material == Canopy)
                return (0.87f + 0.088f * key + 0.15f * stitch) * (0.86f + 0.14f * ao);
            return (level + 0.17f * stitch) * (0.33f + 0.67f * ao);
        }
        case Steel: return 0.22f + 0.61f * facing + 0.27f * spec + 0.28f * sinf(refl.x * 4.5f);
        case Band:
            return (0.914f + 0.060f * facing + 0.11f * n.y + 0.017f * spec) * (0.82f + 0.18f * ao);
        case Crown: {
            V q = cup(p);
            Rotation(-0.38f).apply(q.y, q.z);
            float ridges = sinf(atan2f(q.x - 2.42f, q.z) * 64.f);
            return (0.64f + 0.13f * n.y + 0.17f * spec + 0.10f * ridges) * ao +
                   0.42f * smooth(12.48f, 12.65f, q.y);
        }
        case Gasket: return 0.50f * ao + 0.18f * spec;
        case Port: return 0.18f + 0.13f * spec;
        }
        throw std::logic_error("Unknown headphone material");
    }
};

struct Model {
    Profile profile;
    Part part;
    float side;
    Rotation lid, tilt, pitch, yaw;

    bool sealed() const { return profile.shape == Shape::Pro3 || profile.shape == Shape::Pro; }
    bool classic() const { return profile.shape == Shape::Classic; }

    float earYaw(float progress) const {
        Turn angle = profile.turn();
        if (classic()) {
            // Keep the seated pair mirrored, then expose the curved neck
            // of the left bud and the acoustic face of the right one.
            float settle = smooth(0.55f, 1.f, progress);
            float offset = side > 0 ? -0.123f * settle : 0.71f + 0.087f * settle;
            return angle.dock + (offset - angle.yaw) * smooth(0.f, 0.58f, progress);
        }
        return angle.dock - angle.yaw * smooth(0.f, sealed() ? 0.80f : 0.60f, progress);
    }

    Model(Part part, float progress, float side = 1, Profile profile = profiles[0])
        : profile(profile), part(part), side(side), lid(-1.88f * progress),
          tilt(profile.turn().tilt * smooth(sealed() ? 0.42f : 0.50f, 1.f, progress)),
          pitch(profile.turn().pitch * progress),
          yaw(part == Part::Headphones ? -0.91f : earYaw(progress)) {}

    V local(V p) const {
        if (part == Part::Headphones) {
            yaw.apply(p.x, p.z);
        } else if (part == Part::Lid) {
            p.z += 9.55f;
            lid.apply(p.z, p.y);
            p.z -= 9.55f;
        } else if (part == Part::Ear) {
            p.x *= side;
            tilt.apply(p.x, p.y);
            pitch.apply(p.y, p.z);
            yaw.apply(p.x, p.z);
        }
        return p;
    }

    float shell(V p) const {
        float y = p.y + 6.9f;
        float radius = min(15.6f, profile.halfWidth * 0.56f);
        float outline = box2(abs(p.x) - profile.halfWidth + radius, abs(y) - 23.6f + radius) - radius;
        float front = abs(p.z) - 10.9f + sq(p.x) * 0.0013f + sq(y) * 0.00065f;
        float d = box2(outline + 9.8f, front + 9.8f) - 9.8f;

        float seam = part == Part::Lid ? 0.12f - p.y : p.y + 0.12f;
        d = box2(d + 0.36f, seam + 0.36f) - 0.36f;
        float x = abs(p.x);
        if (part == Part::Base) {
            float notch = len(max(0.f, x - (classic() ? 7.2f : 10.4f)), p.y * 1.9f);
            d = cut(d, len(notch, p.z - 13.4f) - 4.5f, 0.26f);
        }

        // The sockets use the ear's own axes. Extend the widest part of each
        // section toward the opening so the silicone skirt cannot catch the rim.
        V dock = seated({profile.seatX - x, p.y - seatY, p.z});
        auto socket = [&](float offset, float a, float b, float c) {
            const Rotation r(profile.slope());
            V d = dock;
            float widest =
                r.s * (r.c * d.x * (sq(b) - sq(a)) - offset * sq(b)) / (sq(r.s * b) + sq(r.c * a));
            d.y = part == Part::Base ? min(d.y, widest) : max(d.y, widest);
            V q = nozzle(d);
            q.x -= offset;
            return oval(q, a, b, c);
        };
        const V h = profile.head;
        float seat = socket(0.f, h.x + 0.36f, h.y + 0.40f, h.z + 0.33f);
        if (sealed())
            seat = blend(seat,
                         socket(profile.shape == Shape::Pro ? 10.29f : 10.85f, 5.55f, 6.55f, 7.10f),
                         2.5f);
        if (!sealed() && part == Part::Lid) {
            // The rear of the classic dome sits closer to the hinge.
            V relief{profile.seatX - x - h.x * (classic() ? 0.44f : 0.68f), max(0.f, p.y),
                     p.z + h.z * 0.33f};
            seat = blend(seat, oval(relief, h.x * 0.53f, 7.1f, h.z * 0.58f), 2.15f);
        }
        V b = stem(dock);
        // The classic stem sweeps inward below the lip. Flare the well
        // toward the driver without thinning the outside of the case.
        float flare = classic() ? smooth(-12.f, -4.4f, b.y) : 0.f;
        float channel = len(b.x - 1.19f * flare, b.z - 1.45f * flare) -
                        (sealed() ? 3.87f : stemRadius() + 0.36f) - 2.10f * flare;
        channel = box2(channel + 1.f,
                       abs(b.y + (classic() ? 12.35f : 9.f)) - (classic() ? 16.95f : 13.6f) + 1.f) -
                  1.f;
        float shoulder = sealed() ? 6.f - 4.9f * smooth(-1.8f, 2.5f, b.x)
                                  : 4.9f - 4.1f * smooth(-1.8f, 2.f, b.x);
        seat = blend(seat, channel, classic() ? 2.6f : shoulder);
        d = cut(d, seat, 0.65f);
        if (part == Part::Base)
            d = min(d, max(x - (sealed() ? 13.9f : 6.8f), len(p.y, p.z + 9.55f) - 1.12f));
        return d;
    }

    V seated(V p) const {
        const Rotation turn(profile.turn().dock);
        turn.apply(p.x, p.z);
        return p;
    }

    float stemRadius() const { return classic() ? 2.54f : 3.06f; }
    V stem(V p) const {
        if (classic())
            return {p.x + 3.84f, p.y, p.z + 4.68f};
        return {p.x + 5.43f, p.y, p.z - 0.35f};
    }

    // Express the surface in the local frame of the acoustic port.
    V nozzle(V p) const {
        const Rotation slope(profile.slope());
        slope.apply(p.x, p.y);
        return p;
    }

    static float cushion(V q) {
        float radial = len(q.y, q.z * 0.93f);
        float bell = oval({q.x - 10.85f, q.y, q.z}, 5.04f, 6.01f, 6.51f);
        bell = cut(bell, q.x - 8.94f, 0.47f);
        // Under the skirt the silicone curves back towards the snap ring.
        bell = cut(bell, box2(q.x - 10.11f, radial - 5.33f), 0.46f);
        float bore = box2(12.70f - q.x, radial - 2.50f);
        return cut(bell, bore, 1.65f);
    }

    // The original AirPods have an eccentric, curved neck and a tapered
    // earpiece with a nearly vertical grille inset into the front face.
    static float opening(V q) { return len(max(0.f, abs(q.y - 0.84f) - 1.23f), q.z) - 1.49f; }

    static float classicEar(V b, V q) {
        // Sweep a circular section from the contact up a straight post
        // and around a tangent arc into the back of the driver.
        float along = b.x * 0.634f + b.z * 0.773f;
        float across = b.z * 0.634f - b.x * 0.773f;
        float bend = max(0.f, b.y + 11.5f);
        float axis = len(11.35f - along, bend) - 11.35f;
        float shaft = len(axis, across) - 2.54f - 1.46f * smooth(0.f, 11.f, bend);
        shaft = box2(shaft + 0.19f, -27.63f - b.y + 0.19f) - 0.19f;
        shaft = max(shaft, along - 6.2f);
        float ring = box2(len(b.x, b.z) - 2.5f + 0.76f, -b.y - 28.94f + 0.76f) - 0.76f;
        ring = max(ring, b.y + 27.6f);
        float head =
            oval({q.x - 0.20f * q.y, q.y, q.z - 0.12f * q.y}, 7.72f, 6.94f, 6.52f - 0.12f * q.y);
        float plane = 6.94f - q.x;
        head = cut(head, plane, 1.28f);
        head = cut(head, box2(plane + 0.36f, opening(q)), 0.26f);
        return min(ring, blend(head, shaft, 3.74f));
    }

    float speaker(V q) const {
        float height = profile.shape == Shape::Open3 ? 3.70f : 3.96f;
        return len(q.y * (2.16f / height), q.z) - 2.16f;
    }

    float openEar(V p, V b, V q, float head) const {
        float radius = stemRadius() + 0.003f * p.y;
        float end = 1.1f;
        float barrel =
            box2(len(b.x, b.z) - radius + end, max(b.y - 2.3f, -22.1f - b.y) + end) - end;
        float flat = max(abs(b.y + 12.6f) - 2.27f, 0.f);
        barrel = cut(barrel, len(flat, b.z - 5.72f) - 3.f, 0.29f);
        float plane = profile.head.x * 0.865f - q.x;
        head = cut(head, plane, 1.01f);
        head = cut(head, box2(plane + 0.39f, speaker(q)), 0.30f);
        float blendWidth = 4.75f - 3.92f * smooth(-1.8f, 2.f, b.x);
        return blend(head, barrel, blendWidth);
    }

    float ear(V p) const {
        V b = stem(p);
        V q = nozzle(p);
        if (classic())
            return classicEar(b, q);
        float head = oval(q, profile.head.x, profile.head.y, profile.head.z);
        if (!sealed())
            return openEar(p, b, q, head);
        float barrel = len(b.x * 1.02f, b.z) - 3.49f - p.y * 0.004f;
        barrel = box2(barrel + 1.48f, abs(b.y + 9.02f) - 13.04f + 1.48f) - 1.48f;
        float flat = max(abs(b.y + 12.7f) - 2.58f, 0.f);
        barrel = cut(barrel, len(flat, b.z - 6.32f) - 3.05f, 0.35f);

        head = blend(head, barrel, 5.95f - 5.43f * smooth(-1.8f, 2.5f, b.x));
        float neck = box2(abs(q.x - 9.05f) - 2.35f, len(q.y, q.z) - 4.52f);
        head = blend(head, neck, 1.15f);
        if (profile.shape == Shape::Pro)
            q.x += 0.56f;
        return min(head, cushion(q));
    }

    // Depth peel only the portions of the opening lid visible in front
    // of a docked ear. A constant depth plane slices through the shell.
    bool foreground(V hit, V view) const {
        if (part == Part::Base)
            return hit.z > 4.f;
        if (hit.z <= 0.f)
            return false;
        V p{profile.seatX - abs(hit.x), hit.y - seatY, hit.z};
        for (int step = 0; step < 48 && p.z < 10.f; step++) {
            float d = ear(seated(p));
            if (d < 0.015f)
                return false;
            p = p + view * (d * 0.94f);
        }
        return true;
    }

    float distance(V world) const {
        V p = local(world);
        if (part == Part::Headphones)
            return Headset::sample(p).first;
        return part == Part::Ear ? ear(p) : shell(p);
    }

    V normal(V p) const {
        const V dx{0.024f, 0, 0}, dy{0, 0.024f, 0}, dz{0, 0, 0.024f};
        return unit({distance(p + dx) - distance(p - dx), distance(p + dy) - distance(p - dy),
                     distance(p + dz) - distance(p - dz)});
    }

    float ambient(V p, V n) const {
        float occ = 0;
        for (float r : {0.35f, 1.2f, 3.8f, 8.5f, 15.f}) {
            occ += sat(1 - distance(p + n * r) / r);
        }
        return expf(-0.305f * occ);
    }

    static float studio(V r) {
        // Two soft boxes, a ceiling strip and a cool bounce below the table.
        float key = smooth(0.53f, 0.91f, r.y) * smooth(-0.94f, -0.3f, r.z);
        float high = smooth(0.28f, 0.03f, abs(r.x + 0.64f)) * smooth(-0.39f, 0.75f, r.y) *
                     smooth(-0.26f, 0.38f, r.z);
        float rim = smooth(0.18f, 0.f, abs(r.z + 0.26f)) * smooth(0.5f, 0.89f, abs(r.x));
        float edge = smooth(0.22f, 0.f, abs(r.z - 0.3f)) * smooth(0.47f, 0.88f, r.x);
        float foot = smooth(0.22f, 0.f, abs(r.y + 0.86f)) * smooth(0.f, 0.65f, r.z);
        return 0.49f * key + 1.6f * high + 0.8f * rim + 1.15f * edge + 0.18f * foot;
    }

    bool marked(V b, float offset) const {
        if (abs(b.y + offset) >= 0.94f || abs(b.x) >= 0.65f || b.z <= 2.f)
            return false;
        float x = b.x * side, y = b.y + offset;
        bool stamp = abs(x + 0.52f) < 0.12f;
        if (side > 0)
            stamp |= y < -0.72f;
        else {
            stamp |= abs(len(x - 0.01f, y - 0.42f) - 0.46f) < 0.11f && x > 0.f;
            stamp |= abs(y - 0.01f) < 0.11f && x < 0.16f;
            stamp |= abs(y - 0.86f) < 0.11f && x < 0.16f;
            stamp |= y < 0.f && abs(x + 0.59f * y) < 0.12f;
        }
        return stamp;
    }

    static float grille(float u, float v) {
        return 0.12f + 0.105f * sinf(u * 22.f) * sinf(v * 21.f);
    }

    float classicFinish(V p, V q, V b, V n, V refl, float ao, float spec, float facing) const {
        if (b.y < -27.60f) {
            if (b.y < -28.87f && len(b.x, b.z) < 0.88f)
                return grille(b.x, b.z);
            return 0.31f + 0.39f * facing + 0.45f * sinf(refl.x * 5.2f) + 0.33f * spec;
        }
        float hole = opening(q);
        if (q.x > 5.f && hole < 0.05f) {
            float cells = len(q.z, abs(q.y - 0.84f) - 1.15f);
            return grille(q.y, q.z) + 0.095f * smooth(0.90f, 1.4f, cells) + 0.034f;
        }
        float sensor = len((q.x - 6.07f) * 3.12f, q.y - 0.23f);
        if (sensor < 0.81f && abs(q.z) > 2.4f && abs(q.z) < 5.6f)
            return 0.125f + 0.072f * spec + 0.073f * n.y;
        if (p.x < -2.f && len(p.x + 6.17f, p.y + 0.54f) < 0.69f && p.z > 1.8f)
            return 0.09f + 0.081f * spec;
        if (p.z > 4.7f && len(max(0.f, abs(p.x - 3.03f) - 0.30f), p.y + 0.61f) < 0.68f)
            return grille(p.x, p.y) + 0.075f;
        if (p.x < -2.f && p.z > 0. &&
            len((p.z - 3.89f) + 1.55f * (p.y - 4.44f), max(0.f, abs(p.y - 4.44f) - 0.58f)) < 0.48f)
            return grille(p.y, p.z);
        float key = dot(n, unit({-0.20f, 0.63f, 0.81f}));
        float level = 0.864f + 0.106f * key + 0.052f * n.y + 0.014f * facing;
        level += (0.041f + 0.064f * sq(1.f - facing)) * spec;
        level *= 0.62f + 0.38f * ao;
        if(q.x>5.f) level *= 0.72f+0.28f*smooth(0.f,0.49f,hole);
        level-=0.047f*smooth(0.5f,0.f,abs(refl.x+0.38f))*smooth(-5.f,-9.f,b.y);
        if(abs(q.x-4.21f)<0.034f && p.y>-7.f)level*=0.96f;
        if(marked(b,23.67f))level*=0.65f;
        return level;
    }

    // Each opening follows the housing, in local coordinates, throughout
    // the turn. The third generation has a microphone in the sensor recess.
    float openFinish(V p, V q, V b, V n, V refl, float ao, float spec, float facing) const {
        const bool third = profile.shape == Shape::Open3;
        const float aperture = speaker(q);
        if (q.x > 5.f && aperture < 0.05f)
            return grille(q.y, q.z) + 0.035f * spec - 0.045f * smooth(-0.26f, 0.f, aperture);

        if (third) {
            float x = (q.x - 1.78f) * 0.915f, y = (q.y - 3.1f) * 1.05f + x * 0.065f;
            if (p.z > 6.f && len(max(0.f, abs(x) - 1.55f), y) < 1.96f) {
                if (len(x + 1.6f, y) < 1.74f)
                    return grille(x, y);
                return 0.042f + 0.12f * smooth(-0.80f, 0.84f, refl.y) + 0.047f * spec;
            }
        } else {
            float x = (q.x - 5.46f) * 1.20f, y = q.y - 2.25f + 0.03f * x;
            if (p.z > 4.f && len(max(0.f, abs(x) - 0.55f), y) < 1.19f)
                return 0.045f + 0.09f * smooth(-0.80f, 0.84f, refl.y) + 0.06f * spec;
            float vent =
                len((p.x + 0.93f * p.z - 3.36f) * 0.75f, max(0.f, abs(p.z - 4.31f) - 1.84f));
            if (p.y > 4.f && vent < 1.00f)
                return grille(p.x, p.z) + 0.042f * spec;
        }

        // Conductive rings on the first three generations give way to two
        // isolated, oval contacts at the foot of the newer open stems.
        if (third && b.y < -21.45f) {
            float bright = 0.04f + facing * 0.74f + 0.42f * spec + 0.22f * sinf(refl.x * 5.f);
            return n.y < -0.85f ? 0.66f - 0.105f * b.z : bright;
        }
        if (profile.shape == Shape::Open && b.y < -19.4f) {
            float contact = len((abs(b.x) - 2.26f) * 1.29f, b.y + 20.83f);
            if (contact < 0.94f)
                return contact < 0.82f ? 0.47f + 0.39f * facing + 0.18f * spec : 0.54f;
        }

        float key = dot(n, unit({-0.22f, 0.62f, 0.83f}));
        float level = 0.81f + 0.127f * key + 0.06f * n.y + 0.035f * facing;
        level += (0.036f + 0.046f * sq(1.f - facing)) * spec;
        level *= 0.42f + 0.58f * ao;
        level -= 0.035f * smooth(0.5f, 0.f, abs(refl.x - 0.69f));
        if (q.x > 5.f)
            level *= 0.80f + 0.20f * smooth(0.f, 0.42f, aperture);
        level -= 0.036f * smooth(-16.f, -9.f, b.y) * smooth(-4.7f, -8.9f, b.y);
        if (marked(b, 17.8f))
            level *= 0.68f;
        return level;
    }

    float proFinish(V p, V q, V b, V n, V refl, float ao, float spec, float facing, float key,
                    float fresnel) const {
        float level;
        float soft = smooth(-0.75f, 0.96f, key);
        level = (0.56f + 0.40f * soft + 0.065f * n.y) * (0.50f + 0.50f * ao);
        level += (0.065f + 0.12f * fresnel) * spec * ao;
        level += 0.019f * smooth(0.36f, 0.52f, refl.y) * smooth(-0.5f, 0.8f, refl.z);
        // A curved microphone mesh wraps the shoulder of the stem.
        float sy = p.y - 3.13f;
        float slot = len(p.x + 6.32f - 0.24f * sy, max(0.f, abs(sy) - 1.65f));
        V face = p;
        Rotation(0.55f).apply(face.x, face.z);
        face.y -= 3.14f;
        Rotation(0.38f).apply(face.x, face.y);
        float sensor = len(max(0.f, abs(face.x) - 0.97f), face.y);
        if (profile.shape == Shape::Pro) {
            sensor = len(face.x - 0.7f, max(0.f, abs(face.y + 2.3f) - 1.55f)) * 1.25f;
            q.x += 0.56f;
        }
        if (q.x > 8.9f && cushion(q) < 0.014f) {
            float radial = len(q.y, q.z * 0.93f);
            level = (0.84f + 0.14f * key + 0.05f * n.y) * (0.32f + 0.68f * ao);
            level *= 0.72f + 0.28f * smooth(2.49f, 4.29f, radial);
            if (q.x < 12.86f && radial < 2.56f)
                level = 0.26f + 0.11f * sinf(q.z * 19.f) * sinf(q.y * 20.f);
        } else if ((slot < 1.52f || sensor < 1.46f) && p.z > 0.f) {
            float fabric = sinf(p.x * 27.f) * sinf(p.y * 27.f);
            level = (slot < 1.52f ? 0.12f + 0.078f * fabric : 0.018f) +
                    0.11f * smooth(0.32f, 0.38f, refl.y) + spec * 0.046f;
        } else if (b.y < -19.8f) {
            float band = len(max(0.f, abs(b.x) - 1.23f), b.y + 21.10f);
            if (band < 0.87f && abs(b.z) > 1.1f) {
                level = 0.26f + 0.28f * spec + 0.39f * facing;
                if (len(max(0.f, abs(b.x) - 0.66f), b.y + 21.09f) < 0.34f)
                    level = 0.04f;
            }
        } else if (abs(q.x - 4.5f) < 0.033f && p.y > -8.5f) {
            level *= 0.93f;
        } else if (marked(b, 18.1f)) {
            level *= 0.68f;
        }
        return level;
    }

    V shade(V hit, V view) const {
        V p = local(hit), n = normal(hit);
        float facing = sat(dot(n, view));
        V refl = n * (2 * dot(n, view)) - view;
        float spec = studio(refl);
        float ao = ambient(hit, n);
        float key = dot(n, unit({-0.46f, 0.69f, 0.73f}));
        float fresnel = sq(1.f - facing);
        float level;
        if (part == Part::Headphones) {
            level = Headset::finish(p, Headset::sample(p).second, n, refl, facing, ao, spec);
            float tint = 0.021f * (1.f - sat(level));
            return {sat(level - tint), sat(level), sat(level + 1.25f * tint)};
        } else if (part == Part::Ear) {
            V b = stem(p);
            V q = nozzle(p);
            Rotation(sealed() ? 1.04f : 0.69f).apply(b.x, b.z);
            if (classic())
                level = classicFinish(p, q, b, n, refl, ao, spec, facing);
            else if (sealed())
                level = proFinish(p, q, b, n, refl, ao, spec, facing, key, fresnel);
            else
                level = openFinish(p, q, b, n, refl, ao, spec, facing);
        } else {
            float diffuse = (0.78f + 0.19f * key + 0.04f * n.y) * (0.37f + 0.63f * ao);
            level = diffuse * (1 - 0.10f * fresnel) + spec * (0.095f + 0.16f * fresnel) * ao;
            level *= 0.985f + 0.046f * smooth(-25.f, 10.f, p.y) - 0.045f * smooth(-15.f, 25.f, p.x);
            if (!sealed()) {
                if (part == Part::Lid && p.y < 0.59f) {
                    float edge =
                        box2(abs(p.x) - profile.halfWidth + 10.15f, abs(p.z) - 0.46f) - 10.15f;
                    level *= 1.f - 0.11f * smooth(0.39f, 0.02f, abs(edge + 1.2f));
                }
                // The lid wells receive diffuse bounce from the open case.
                float bounce = part == Part::Lid ? 0.42f : 0.25f;
                level = level * (1.f - bounce) + 0.91f * bounce;
            }
            if (classic()) {
                // Broad soft reflectors across the white case.
                float highlight = smooth(0.33f, 0.f, abs(abs(n.x)-0.48f));
                level = 0.91f + 0.68f * (level - 0.91f) + 0.045f * highlight * facing;
            }
            if (part == Part::Base) {
                float led = len(p.x, p.y + 9.2f);
                float rim = smooth(0.f, -1.65f, p.y);
                level *= sealed() ? 0.68f + 0.32f * rim : 0.83f + 0.17f * rim;
                level +=
                    smooth(0.42f, 0.f, abs(refl.x + 0.12f)) * smooth(0.f, 0.8f, refl.z) * 0.045f;
                level -=
                    smooth(0.33f, 0.f, abs(refl.x - 0.15f)) * smooth(0.f, 0.8f, refl.z) * 0.035f;
                level *= 1.f - 0.65f * smooth(0.90f, 0.55f, led) * smooth(8.f, 10.f, p.z);
                if (p.z < -8.4f && abs(p.x) < 13.91f && p.y > -0.1f)
                    level = 0.32f + 0.28f * spec + 0.25f * facing;
            }
        }
        float cool = 0.032f * (1 - smooth(0.47f, 1.f, level));
        return {sat(level - cool), sat(level - cool * 0.38f), sat(level + cool * 0.74f)};
    }
};

struct Pixel {
    unsigned char r, g, b, a;
};

struct Atlas {
    int width, height, cols, rows, density, aa;
    std::vector<Pixel> data;
    Atlas(int w, int h, int cols, int rows, int density, int aa)
        : width(w * density), height(h * density), cols(cols), rows(rows), density(density), aa(aa),
          data(width * height * cols * rows) {}

    void render(const Model &model, int frame, float top, int mask = -1) {
        const V view = model.part == Part::Headphones ? V{0, 0.018f, 0.999838f}
                                                      : V{0, 0.17364818f, 0.98480775f};
        const V up{0, view.z, -view.y};
        // The exposed pair uses frames 6..11 on each side. Keep the
        // camera within 60 degrees of the outward acoustic axis.
        if (model.part == Part::Ear && frame % 12 >= 6 && model.nozzle(model.local(view)).x < 0.5f)
            throw std::runtime_error("Bore faces away in ear frame " + std::to_string(frame));
        // Grazing rays need more steps along the canopy and open-ear sockets.
        const int steps = model.part == Part::Headphones || !model.sealed() ? 520 : 140;
#pragma omp parallel for schedule(dynamic, 8)
        for (int y = 0; y < height; y++) {
            for (int x = 0; x < width; x++) {
                V color{};
                int covered = 0, front = 0;
                V frontColor{};
                for (int j = 0; j < aa; j++) {
                    for (int i = 0; i < aa; i++) {
                        float u = (x - width * 0.5f + (i + 0.5f) / aa) / density;
                        float v = top - (y + (j + 0.5f) / aa) / density;
                        V orig = V{u, 0, 0} + up * v;
                        float t = 24.f;
                        for (int step = 0; step < steps && t > -40; step++) {
                            V hit = orig + view * t;
                            float d = model.distance(hit);
                            if (d < 0.005f) {
                                V rgb = model.shade(hit, view);
                                color = color + rgb;
                                covered++;
                                if (mask >= 0 && model.foreground(hit, view)) {
                                    front++;
                                    frontColor = frontColor + rgb;
                                }
                                break;
                            }
                            t -= d * 0.94f;
                        }
                    }
                }
                put(frame, x, y, color, covered);
                if (mask >= 0)
                    put(mask, x, y, frontColor, front);
            }
        }
        // A clipped silhouette also bleeds into adjacent frames at fractional scale.
        if (model.part == Part::Ear || model.part == Part::Headphones) {
            int stride = width * cols;
            int start = frame / cols * height * stride + frame % cols * width;
            for (int y = 0; y < height; y++) {
                for (int x = 0; x < width; x++) {
                    if (x && y && x != width - 1 && y != height - 1)
                        continue;
                    if (data.at(start + y * stride + x).a)
                        throw std::runtime_error("Clipped product frame " + std::to_string(frame));
                }
            }
        }
    }

    void put(int frame, int x, int y, V color, int count) {
        if (!count)
            return;
        int i = (y + (frame / cols) * height) * width * cols + x + (frame % cols) * width;
        auto byte = [](float x) { return static_cast<unsigned char>(sat(x) * 255 + 0.5f); };
        data.at(i) = {byte(color.x / count), byte(color.y / count), byte(color.z / count),
                      byte(float(count) / (aa * aa))};
    }

    void penumbra(int frame) {
        for (int y = 0; y < height; y++) {
            for (int x = 0; x < width; x++) {
                float u = (x + 0.5f) / width - 0.5f;
                float v = (y + 0.5f) / height - 0.5f;
                float a = 0.43f * expf(-19 * sq(u) - 45 * sq(v));
                a += 0.57f * expf(-28 * sq(u) - 440 * sq(v));
                data[(y + frame * height) * width + x] = {12, 17, 28,
                                                          static_cast<unsigned char>(a * 255.f)};
            }
        }
    }

    void save(std::filesystem::path path) const {
        uint8_t *output = nullptr;
        size_t n = WebPEncodeRGBA(reinterpret_cast<const uint8_t *>(data.data()), width * cols,
                                  height * rows, width * cols * 4, 98.f, &output);
        if (!n)
            throw std::runtime_error("WebP encode failed");
        std::ofstream stream(path, std::ios::binary);
        stream.write(reinterpret_cast<char *>(output), n);
        WebPFree(output);
        if (!stream)
            throw std::runtime_error("Cannot write " + path.string());
    }
};

int main(int argc, char **argv) {
    std::filesystem::path out = argc > 1 ? argv[1] : "desktop/assets/product";
    std::filesystem::create_directories(out);
    int density = argc > 2 ? std::stoi(argv[2]) : 8;
    int aa = argc > 3 ? std::stoi(argv[3]) : 3;
    if (density < 4 || density > 16 || aa < 1 || aa > 8)
        throw std::invalid_argument("Density must be 4..16 and samples per axis 1..8");
    for (auto profile : profiles) {
        auto path = [&](const char *name) { return out / (std::string(profile.prefix) + name); };
        Atlas body(66, 36, 1, 3, density, aa);
        body.render({Part::Base, 0, 1, profile}, 0, 3, 1);
        body.penumbra(2);
        body.save(path("case.webp"));

        Atlas buds(profile.tile(), profile.tile(), 4, 6, density, aa);
        for (int i = 0; i < 12; i++) {
            for (int j = 0; j < 2; j++)
                buds.render({Part::Ear, i / 11.f, j == 0 ? 1.f : -1.f, profile}, i + j * 12, 12);
        }
        buds.save(path("buds.webp"));

        Atlas lid(66, 30, 4, 10, density * 3 / 4, aa);
        for (int i = 0; i < 30; i++)
            lid.render({Part::Lid, i / 29.f, 1, profile}, i, 27, i < 10 ? i + 30 : -1);
        lid.save(path("lid.webp"));
    }
    Atlas max(56, 54, 1, 1, density * 2, aa);
    max.render({Part::Headphones, 0}, 0, 25);
    max.save(out / "max.webp");
    return 0;
}
