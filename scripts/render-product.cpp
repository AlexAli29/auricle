// Signed distance fields for the offline mesh baker. +Y up, +Z towards the listener.
// See bake-product.py for sampling, surface reduction and binary format.
#include <algorithm>
#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <utility>
#include <vector>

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

enum class Part { Base, Lid, Ear, Headphones, Smart };
enum class Shape { Pro3, Pro, Classic, Open3, Open };

struct Profile {
    Shape shape;
    float halfWidth, seatX, bottom, top, depth;
    V head;
    float dock() const {
        if (shape == Shape::Pro3) return -0.04f;
        if (shape == Shape::Classic) return 0.75f;
        return shape == Shape::Open || shape == Shape::Open3 ? -0.12f : -0.20f;
    }
    float slope() const {
        if (shape == Shape::Pro3) return 0.16f;
        return shape == Shape::Classic ? -0.1f : 0.46f;
    }
};
constexpr Profile profiles[] = {
    {Shape::Pro3, 31.1f, 16.95f, 31.8f, 15.4f, 10.9f, {10.32f, 8.08f, 9.50f}},
    {Shape::Pro, 30.3f, 16.4f, 29.1f, 16.1f, 10.85f, {10.06f, 7.64f, 9.15f}},
    {Shape::Classic, 20.15f, 9.40f, 35.8f, 17.7f, 10.65f, {8.33f, 7.5f, 7.09f}},
    {Shape::Open3, 27.2f, 14.1f, 30.2f, 16.2f, 10.69f, {10.55f, 8.53f, 9.3f}},
    {Shape::Open, 25.05f, 13.0f, 30.1f, 16.1f, 10.6f, {10.11f, 8.03f, 8.86f}},
};


// The cups share a single head coordinate system. Pivot each baffle inwards
// about its arm, then turn the complete headset towards the camera.
struct Headset {
    enum Material { Aluminium, Knit, Canopy, Steel, Band, Gasket, Driver, Crown, Port, Leather };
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

    // Folded cups rest side by side inside the leather wrap. The top flap
    // and the two side seams are separate surfaces with rolled edges.
    static Hit wrapped(V p) {
        float x=abs(p.x);
        V b{x-12.5f,p.y+14.6f,p.z};
        Rotation(0.52f).apply(b.x,b.y);
        float ring=(contour(b.y,b.x)-1.f)*9.69f;
        float shell=box2(ring+2.25f,abs(b.z)-3.1f)-2.25f;
        float flank=box2(ring+0.12f,abs(b.z)-4.34f)-2.25f;
        float middle=box2(x-9.f,abs(p.y+11.7f)-6.8f)-3.45f;
        float joint=box2(middle+1.25f,abs(p.z)-4.72f)-1.58f;
        float wrap=blend(flank,joint,3.12f);
        wrap=max(wrap,p.y+3.74f);
        float fold=box2(x-8.45f,min(p.y+8.6f,0.f)*-1.f)-4.7f;
        float flap=box2(fold+0.46f,abs(p.z-6.64f)+0.10f)-0.61f;
        flap=max(flap,p.y+1.22f);
        float spine=box2(x-12.43f,abs(p.z)-6.35f)-0.52f;
        spine=max(spine,abs(p.y+4.55f)-3.28f);
        return min({frame(p),Hit{shell,Aluminium},Hit{wrap,Leather},
                    Hit{flap,Leather},Hit{spine,Leather}});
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

};

struct Model {
    Profile profile;
    Part part;
    bool sealed() const { return profile.shape == Shape::Pro3 || profile.shape == Shape::Pro; }
    bool classic() const { return profile.shape == Shape::Classic; }

    float shell(V p) const {
        float height = (profile.bottom + profile.top) * 0.5f;
        float y = p.y + profile.bottom - height;
        float radius = min(15.2f, profile.halfWidth * 0.54f);
        float outline = box2(abs(p.x) - profile.halfWidth + radius, abs(y) - height + radius) - radius;
        // Broad face, continuously curving roll-off into the sidewall.
        float front = abs(p.z) - profile.depth + sq(p.x) * 0.00094f + sq(y) * 0.00048f;
        float round = profile.depth - 1.12f;
        float d = box2(outline + round, front + round) - round;

        float innerWall = d + 0.76f;
        float seam = part == Part::Lid ? 0.12f - p.y : p.y + 0.12f;
        d = box2(d + 0.36f, seam + 0.36f) - 0.36f;
        float x = abs(p.x);
        if (part == Part::Base) {
            float notch = len(max(0.f, x - (classic() ? 7.2f : 10.4f)), p.y * 1.9f);
            d = cut(d, len(notch, p.z - 13.9f) - 4.03f, 0.26f);
        }

        // The sockets use the ear's own axes. Extend the widest part of each
        // section toward the opening so the silicone skirt cannot catch the rim.
        float seatY = profile.shape == Shape::Pro3 ? 2.65f : 4.4f;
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
                         socket(profile.shape == Shape::Pro ? 10.29f : 10.85f, 5.30f, 6.55f, 7.10f),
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
        if (part == Part::Lid && sealed()) {
            // One smooth pocket surrounds the dome and skirt. Lose the stem
            // channel above the parting plane and round off the inner corners.
            float offset = profile.shape == Shape::Pro3 ? 14.2f : 14.f;
            float span = profile.halfWidth - offset - 2.65f;
            V v{x-offset, max(0.f,p.y-3.2f),p.z};
            v.x = std::copysign(max(0.f,abs(v.x)-(span-9.6f)),v.x);
            seat = oval(v,9.6f,10.15f,9.13f);
        }
        // Retain a continuous wall at the curved ends of the shorter cases.
        d = cut(d, max(seat, innerWall), 0.38f);
        if (part == Part::Base)
            d = min(d, max(x - (profile.halfWidth * 0.46f), len(p.y, p.z + 9.55f) - 1.12f));
        return d;
    }

    V seated(V p) const {
        const Rotation turn(profile.dock());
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

    float cushion(V q) const {
        float radial = len(q.y, q.z * 0.93f);
        float bell = oval({q.x - 10.85f, q.y, q.z}, 5.04f, 6.01f, 6.51f);
        if (profile.shape == Shape::Pro3) {
            float edge = len(q.y, q.z * 0.932f);
            bell = box2(abs(q.x-12.06f)-1.08f, edge-3.11f)-2.78f;
        }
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
        // The Pro 3 shell narrows towards the larger, canted silicone flange.
        V hull = q;
        if (profile.shape == Shape::Pro3) {
            hull.y += 0.52f * sq(q.x / 10.f);
            hull.z += 0.068f * q.x;
        }
        float head = oval(hull, profile.head.x, profile.head.y, profile.head.z);

        if (!sealed())
            return openEar(p, b, q, head);
        float barrel = len(b.x * 1.02f, b.z) - (profile.shape == Shape::Pro3 ? 3.32f : 3.49f) - p.y * 0.004f;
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

    float distance(V p) const {
        if (part == Part::Smart) return Headset::wrapped(p).first;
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

};

int main(int argc, char **argv) {
    if (argc != 8) return 1;
    Model model{profiles[std::atoi(argv[1])], Part(std::atoi(argv[2]))};
    float step = std::atof(argv[3]);
    int w = std::atoi(argv[4]), h = std::atoi(argv[5]), d = std::atoi(argv[6]);
    int count = std::atoi(argv[7]);
    if (!count) {
        std::vector<float> field(w * h * d);
#pragma omp parallel for schedule(dynamic)
        for (int x = 0; x < w; ++x)
            for (int y = 0; y < h; ++y)
                for (int z = 0; z < d; ++z)
                    field[(x*h+y)*d+z] = model.distance({
                        (x-w/2)*step, (y-h/2)*step, (z-d/2)*step});
        return fwrite(field.data(), sizeof(float), field.size(), stdout) != field.size();
    }
    std::vector<V> points(count);
    std::vector<float> out(8*count);
    if (fread(points.data(), sizeof(V), count, stdin) != size_t(count)) return 1;
#pragma omp parallel for
    for (int i = 0; i < count; ++i) {
        V p = points[i];
        // Project decimated vertices back onto the isosurface. Never use
        // triangle normals on the specular shell or the silicone lip.
        for (int j=0; j<3; ++j)
            p = p - model.normal(p) * model.distance(p);
        V n = model.normal(p);
        float material = model.part == Part::Headphones ? Headset::sample(p).second :
                         model.part == Part::Smart ? Headset::wrapped(p).second : 0;
        float row[] = {p.x,p.y,p.z,n.x,n.y,n.z,model.ambient(p,n),material};
        std::copy(row,row+8,out.data()+8*i);
    }
    return fwrite(out.data(), sizeof(float), out.size(), stdout) != out.size();
}
