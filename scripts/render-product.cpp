// Offline, deterministic studio renders for desktop/src/product.rs.
// Units are millimetres. Projection is orthographic, +Y up, +Z facing the camera.
// Regeneration and asset layout are documented in docs/auricle-v2/PRODUCT.md.
#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <stdexcept>
#include <string>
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

enum class Part { Base, Lid, Ear };

constexpr float dockYaw = -0.20f;
constexpr float nozzleSlope = 0.46f;
constexpr float seatX = 16.95f;
constexpr float seatY = 4.4f;

struct Model {
    Part part;
    float side;
    Rotation lid, tilt, pitch, yaw;

    Model(Part part, float progress, float side = 1)
        : part(part), side(side), lid(-1.88f * progress), tilt(-0.56f * smooth(0.f, 1.f, progress)),
          pitch(0.44f * progress), yaw(dockYaw + 0.71f * progress) {}

    V local(V p) const {
        if (part == Part::Lid) {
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
        float radius = 15.6f;
        float outline = box2(abs(p.x) - 31.1f + radius, abs(y) - 23.6f + radius) - radius;
        float front = abs(p.z) - 10.9f + sq(p.x) * 0.0013f + sq(y) * 0.00065f;
        float d = box2(outline + 9.8f, front + 9.8f) - 9.8f;

        float seam = part == Part::Lid ? 0.12f - p.y : p.y + 0.12f;
        d = box2(d + 0.36f, seam + 0.36f) - 0.36f;
        float x = abs(p.x);
        if (part == Part::Base) {
            float notch = len(max(0.f, x - 10.4f), p.y * 1.9f);
            d = cut(d, len(notch, p.z - 13.4f) - 4.5f, 0.26f);
        }

        // The sockets use the ear's own axes. Extend the widest part of each
        // section toward the opening so the silicone skirt cannot catch the rim.
        V dock = seated({seatX - x, p.y - seatY, p.z});
        auto socket = [&](float offset, float a, float b, float c) {
            const Rotation r(nozzleSlope);
            V d = dock;
            float widest = r.s * (r.c * d.x * (sq(b) - sq(a)) - offset * sq(b)) /
                           (sq(r.s * b) + sq(r.c * a));
            d.y = part == Part::Base ? min(d.y, widest) : max(d.y, widest);
            V q = nozzle(d);
            q.x -= offset;
            return oval(q, a, b, c);
        };
        float seat = socket(0.f, 10.68f, 8.48f, 9.83f);
        float tip = socket(10.85f, 5.55f, 6.55f, 7.10f);
        seat = blend(seat, tip, 2.5f);
        V b = stem(dock);
        float channel = len(b.x, b.z) - 3.87f;
        channel = box2(channel + 1.f, abs(b.y + 9.f) - 13.6f + 1.f) - 1.f;
        seat = blend(seat, channel, 6.f - 4.9f * smooth(-1.8f, 2.5f, b.x));
        d = cut(d, seat, 0.65f);
        if (part == Part::Base)
            d = min(d, max(x - 13.9f, len(p.y, p.z + 9.55f) - 1.12f));
        return d;
    }

    static V seated(V p) {
        const Rotation turn(dockYaw);
        turn.apply(p.x, p.z);
        return p;
    }

    static V stem(V p) { return {p.x + 5.43f, p.y, p.z - 2.35f}; }

    // The acoustic axis slopes down from the crown towards the canal.
    static V nozzle(V p) {
        const Rotation slope(nozzleSlope);
        slope.apply(p.x, p.y);
        return p;
    }

    static float cushion(V q) {
        float radial = len(q.y, q.z * 0.93f);
        float bell = oval({q.x - 10.85f, q.y, q.z}, 5.04f, 6.01f, 6.51f);
        bell = cut(bell, q.x - 8.94f, 0.47f);
        // Under the skirt the silicone curves back towards the snap ring.
        bell = cut(bell, box2(q.x - 10.11f, radial - 5.33f), 0.46f);
        float bore = box2(12.21f - q.x, radial - 2.45f);
        return cut(bell, bore, 1.54f);
    }

    float ear(V p) const {
        V b = stem(p);
        float barrel = len(b.x * 1.02f, b.z) - 3.49f - p.y * 0.004f;
        barrel = box2(barrel + 1.48f, abs(b.y + 9.02f) - 13.04f + 1.48f) - 1.48f;
        float flat = max(abs(b.y + 12.7f) - 2.58f, 0.f);
        barrel = cut(barrel, len(flat, b.z - 6.32f) - 3.05f, 0.35f);

        V q = nozzle(p);
        float head = oval(q, 10.32f, 8.08f, 9.50f);
        head = blend(head, barrel, 5.95f - 5.43f * smooth(-1.8f, 2.5f, b.x));
        float neck = box2(abs(q.x - 9.05f) - 2.35f, len(q.y, q.z) - 4.52f);
        head = blend(head, neck, 1.15f);
        return min(head, cushion(q));
    }

    // Depth peel only the portions of the opening lid visible in front
    // of a docked ear. A constant depth plane slices through the shell.
    bool foreground(V hit, V view) const {
        if (part == Part::Base)
            return hit.z > 4.f;
        if (hit.z <= 0.f)
            return false;
        V p{seatX - abs(hit.x), hit.y - seatY, hit.z};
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

    V shade(V hit, V view) const {
        V p = local(hit), n = normal(hit);
        float facing = sat(dot(n, view));
        V refl = n * (2 * dot(n, view)) - view;
        float spec = studio(refl);
        float ao = ambient(hit, n);
        float key = dot(n, unit({-0.46f, 0.69f, 0.73f}));
        float fresnel = sq(1.f - facing);
        float level;
        if (part == Part::Ear) {
            V b = stem(p);
            V q = nozzle(p);
            float soft = smooth(-0.75f, 0.96f, key);
            level = (0.51f + 0.44f * soft + 0.048f * n.y) * (0.36f + 0.64f * ao);
            level += (0.026f + 0.125f * fresnel) * spec * ao;
            level += 0.068f * smooth(0.47f, 0.505f, refl.y) * smooth(-0.5f, 0.8f, refl.z);
            // A curved microphone mesh wraps the shoulder of the stem.
            float sy = p.y - 3.13f;
            float slot = len(p.x + 6.32f - 0.24f * sy, max(0.f, abs(sy) - 1.65f));
            float dy = p.y + 4.03f;
            float sensor = len(p.x - 5.88f - 0.48f * dy, max(0.f, abs(dy) - 1.65f));
            if (q.x > 8.9f && cushion(q) < 0.014f) {
                float radial = len(q.y, q.z * 0.93f);
                level = (0.77f + 0.215f * key + 0.05f * n.y) * ao;
                if (q.x < 12.37f && radial < 2.6f)
                    level = 0.18f + 0.07f * sinf(q.z * 19.f) * sinf(q.y * 20.f);
            } else if ((slot < 1.52f || sensor < 0.90f) && p.z > 0.f) {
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
            } else if (abs(b.y + 18.1f) < 0.94f && abs(b.x) < 0.65f && b.z > 2.f) {
                float x = b.x * side, y = b.y + 18.1f;
                bool stamp = abs(x + 0.52f) < 0.12f;
                if (side > 0)
                    stamp |= y < -0.72f;
                else {
                    stamp |= abs(len(x - 0.01f, y - 0.42f) - 0.46f) < 0.11f && x > 0.f;
                    stamp |= abs(y - 0.01f) < 0.11f && x < 0.16f;
                    stamp |= abs(y - 0.86f) < 0.11f && x < 0.16f;
                    stamp |= y < 0.f && abs(x + 0.59f * y) < 0.12f;
                }
                if (stamp)
                    level *= 0.68f;
            }
        } else {
            float diffuse = (0.68f + 0.32f * key + 0.05f * n.y) * ao;
            level = diffuse * (1 - 0.14f * fresnel) + spec * (0.19f + 0.24f * fresnel) * ao;
            level *= 0.985f + 0.046f * smooth(-25.f, 10.f, p.y) - 0.045f * smooth(-15.f, 25.f, p.x);
            if (part == Part::Base) {
                float led = len(p.x, p.y + 9.2f);
                level *= 0.68f + 0.32f * smooth(0.f, -1.65f, p.y);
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
        constexpr V view{0, 0.17364818f, 0.98480775f};
        constexpr V up{0, view.z, -view.y};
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
                        for (int step = 0; step < 140 && t > -40; step++) {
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
        if (model.part == Part::Ear) {
            int stride = width * cols;
            int start = frame / cols * height * stride + frame % cols * width;
            for (int y = 0; y < height; y++) {
                for (int x = 0; x < width; x++) {
                    if (x && y && x != width - 1 && y != height - 1)
                        continue;
                    if (data.at(start + y * stride + x).a)
                        throw std::runtime_error("Clipped ear frame " + std::to_string(frame));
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
    Atlas body(66, 36, 1, 3, density, aa);
    body.render({Part::Base, 0}, 0, 3, 1);
    body.penumbra(2);
    body.save(out / "case.webp");

    Atlas buds(36, 36, 4, 6, density, aa);
    for (int i = 0; i < 12; i++) {
        for (int j = 0; j < 2; j++)
            buds.render({Part::Ear, i / 11.f, j == 0 ? 1.f : -1.f}, i + j * 12, 12);
    }
    buds.save(out / "buds.webp");

    Atlas lid(66, 30, 4, 10, density * 3 / 4, aa);
    for (int i = 0; i < 30; i++) {
        lid.render({Part::Lid, i / 29.f}, i, 27, i < 10 ? i + 30 : -1);
    }
    lid.save(out / "lid.webp");
    return 0;
}
