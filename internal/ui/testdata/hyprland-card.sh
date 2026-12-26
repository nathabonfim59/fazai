#!/bin/bash
# Gives a throwaway VM the virtual graphics card that live-hyprland.sh runs Hyprland on: vkms has the
# screen, vgem the render node Mesa wants. Run it once per VM, as a user who may use sudo.
set -euo pipefail
systemd-detect-virt --quiet --vm || {
	echo "hyprland-card: this isn't a virtual machine" >&2
	exit 1
}
if compgen -G "/dev/dri/card*" >/dev/null; then
	echo "hyprland-card: this machine has a graphics card already" >&2
	exit 1
fi
# A seat of its own keeps the VM's X server from taking the card as soon as it appears.
echo 'SUBSYSTEM=="drm", KERNEL=="card*", ENV{ID_SEAT}="seat-fazai", TAG+="seat-fazai"' |
	sudo tee /etc/udev/rules.d/99-fazai-seat.rules >/dev/null
sudo udevadm control --reload
sudo modprobe vkms
sudo modprobe vgem
sudo udevadm settle
ls -l /dev/dri
