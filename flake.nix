{
  description = "vmgen - cloud-init VMs on quickemu, with a local web UI";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      # everything the scripts call (systemctl, loginctl, journalctl and sudo are left to the host)
      runtimeDeps = pkgs: with pkgs; [
        bash coreutils gawk gnused gnugrep findutils util-linux iproute2 openssh rsync inotify-tools
        cloud-utils quickemu qemu wget curl jq python3 ttyd virtiofsd awscli2 xauth mise
      ];
    in
    {
      packages = forAll (pkgs: rec {
        vmgen = pkgs.buildGoModule {
          pname = "vmgen";
          version = "4.0";
          src = pkgs.lib.cleanSource ./.;
          vendorHash = null; # dependencies are vendored in ./vendor
          subPackages = [ "cmd/vmgen" ];
          nativeBuildInputs = [ pkgs.makeWrapper ];
          doCheck = false; # the tests run in checks.tests
          # the program looks for dotfiles-vmgen next to itself, so both live in share/vmgen
          postInstall = ''
            mkdir -p $out/share/vmgen
            mv $out/bin/vmgen $out/share/vmgen/vmgen
            cp -rL dotfiles-vmgen $out/share/vmgen/
            makeWrapper $out/share/vmgen/vmgen $out/bin/vmgen \
              --prefix PATH : ${pkgs.lib.makeBinPath (runtimeDeps pkgs)}
          '';
          meta = {
            description = "Create and manage cloud-init VMs on quickemu";
            mainProgram = "vmgen";
            platforms = systems;
          };
        };
        default = vmgen;
      });

      apps = nixpkgs.lib.genAttrs systems (system: rec {
        vmgen = { type = "app"; program = "${self.packages.${system}.vmgen}/bin/vmgen"; };
        default = vmgen;
      });

      # nix develop: the same tools plus linting, for working on vmgen itself
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = (runtimeDeps pkgs) ++ [ pkgs.go pkgs.gopls ];
        };
      });

      # nix flake check: vet and run the Go tests (no network, no real VMs)
      checks = forAll (pkgs: {
        tests = pkgs.buildGoModule {
          pname = "vmgen-tests";
          version = "4.0";
          src = pkgs.lib.cleanSource ./.;
          vendorHash = null;
          nativeBuildInputs = runtimeDeps pkgs;
          buildPhase = "go vet ./...";
          checkPhase = "go test ./...";
          doCheck = true;
          installPhase = "touch $out";
        };
      });
    };
}
