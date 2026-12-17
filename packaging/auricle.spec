Name:           auricle
Version:        2.0.0
Release:        0.1.alpha1%{?dist}
Summary:        AirPods integration for Linux
License:        MIT
URL:            https://github.com/AlexAli29/auricle
Requires:       bluez, python3, python3-gobject, gtk4, libadwaita, vulkan-loader
Recommends:     pipewire-utils, wireplumber, libmysofa, pulseaudio-utils

%description
Auricle includes the per-user accessory daemon, desktop agent,
native GPUI controls and GTK companion.

%install
mkdir -p %{buildroot}
cp -a %{_topdir}/stage/usr %{buildroot}/

%files
%license %{_datadir}/licenses/auricle/LICENSE
%license %{_datadir}/licenses/auricle/THIRD_PARTY.txt
%{_bindir}/auricle*
%{_datadir}/applications/dev.auricle.*.desktop
%{_datadir}/icons/hicolor/*/apps/dev.auricle.Auricle.*
%{_datadir}/auricle
/usr/lib/systemd/user/auricle*.service
