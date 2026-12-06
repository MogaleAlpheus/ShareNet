%global debug_package %{nil}
%global _build_id_links none

Name:           sharenet
Version:        0.3.0
Release:        1%{?dist}
Summary:        Share a phone's VPN with this computer

License:        MIT
URL:            https://github.com/MogaleAlpheus/ShareNet
Source0:        %{name}-%{version}.tar.gz

# The tray window links WebKitGTK through cgo, and the bundled engine and adb
# are x86-64 binaries from the release payload, so the arch is not free.
ExclusiveArch:  x86_64

BuildRequires:  golang >= 1.22
BuildRequires:  gcc
BuildRequires:  pkgconfig(gtk+-3.0)
BuildRequires:  pkgconfig(webkit2gtk-4.1)

Requires:       polkit
Requires:       iproute
Requires:       systemd-resolved
Requires:       libnotify
Requires:       desktop-file-utils

%description
ShareNet shares a phone's VPN with a computer. It finds the phone over adb,
opens its connection as a local proxy, and runs a tun2socks engine against it so
the desktop can use the phone's network without a hotspot.

It ships two front ends for the same tunnel: a tray window, and the command line
the window drives. Everything that needs root — the tunnel adapter, the routes
and the resolver — runs in a small helper that polkit starts on demand, so the
window itself never runs as root.

%prep
%setup -q

%build
cd linux
# The desktop module asks for a Go newer than a distribution may ship; let the
# toolchain directive fetch the one it wants rather than editing its go.mod.
export GOTOOLCHAIN=auto
export GOFLAGS=-mod=mod

CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X main.Version=%{version}" \
  -o sharenet-cli ./cmd/sharenet

# Wails embeds frontend/dist, so the page has to be there before the window is
# compiled; the Wails CLI is not needed, a plain go build is enough.
mkdir -p desktop/frontend/dist
cp desktop/frontend/index.html desktop/frontend/dist/index.html
cd desktop
CGO_ENABLED=1 go build -tags "production webkit2_41" -trimpath \
  -ldflags "-s -w -X main.Version=%{version}" \
  -o ../sharenet-desktop .

%install
install -Dpm 0755 linux/sharenet-cli %{buildroot}%{_bindir}/sharenet
install -Dpm 0755 linux/sharenet-desktop %{buildroot}%{_bindir}/sharenet-desktop

# The engine and adb ride along, exactly as the Windows payload and install.sh
# carry them. adb stays out of PATH so it cannot shadow another platform-tools.
install -Dpm 0755 linux/tools/tun2socks %{buildroot}%{_bindir}/tun2socks
install -Dpm 0755 linux/tools/adb %{buildroot}%{_libexecdir}/sharenet/adb

install -Dpm 0644 logo/ShareNet_Logo.svg \
  %{buildroot}%{_datadir}/icons/hicolor/scalable/apps/sharenet.svg

install -d %{buildroot}%{_datadir}/applications
sed 's|@EXEC@|%{_bindir}/sharenet-desktop|' \
  linux/packaging/sharenet.desktop \
  > %{buildroot}%{_datadir}/applications/sharenet.desktop

# The policy names the executable and the one argument it may be started with.
install -d %{buildroot}%{_datadir}/polkit-1/actions
sed 's|@EXEC@|%{_bindir}/sharenet|' \
  linux/packaging/com.sharenet.helper.policy \
  > %{buildroot}%{_datadir}/polkit-1/actions/com.sharenet.helper.policy

%post
/usr/bin/update-desktop-database -q %{_datadir}/applications &>/dev/null || :
/usr/bin/gtk-update-icon-cache -q -t %{_datadir}/icons/hicolor &>/dev/null || :

%postun
/usr/bin/update-desktop-database -q %{_datadir}/applications &>/dev/null || :
/usr/bin/gtk-update-icon-cache -q -t %{_datadir}/icons/hicolor &>/dev/null || :

%files
%{_bindir}/sharenet
%{_bindir}/sharenet-desktop
%{_bindir}/tun2socks
%{_libexecdir}/sharenet/adb
%{_datadir}/applications/sharenet.desktop
%{_datadir}/polkit-1/actions/com.sharenet.helper.policy
%{_datadir}/icons/hicolor/scalable/apps/sharenet.svg
%doc README.md
%license linux/packaging/licenses/ShareNet-LICENSE.txt linux/packaging/licenses/tun2socks-LICENSE.txt

%changelog
* Sun Dec 06 2026 Mogale Alpheus <mogalealpheus@users.noreply.github.com> - 0.3.0-1
- Package the tray window, the helper it asks polkit for, the CLI and the
  bundled engine and adb for Fedora.
