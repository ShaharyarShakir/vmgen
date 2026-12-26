{
  description = "vmgen - development environments in small Debian VMs";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      # what vmgen runs on this computer
      runtimeDeps = pkgs: with pkgs; [ coreutils util-linux openssh qemu virtiofsd passt nftables mise ];
    in
    {
      packages = forAll (pkgs: rec {
        vmgen = pkgs.buildGoModule {
          pname = "vmgen";
          version = "0.2.0";
          src = pkgs.lib.cleanSource ./.;
          vendorHash = null; # dependencies are vendored in ./vendor
          subPackages = [ "cmd/vmgen" ];
          nativeBuildInputs = [ pkgs.makeWrapper pkgs.installShellFiles ];
          doCheck = false; # the tests run in checks.tests
          postInstall = ''
            mkdir -p $out/share/vmgen
            mv $out/bin/vmgen $out/share/vmgen/vmgen
            makeWrapper $out/share/vmgen/vmgen $out/bin/vmgen \
              --prefix PATH : ${pkgs.lib.makeBinPath (runtimeDeps pkgs)}
            installShellCompletion --cmd vmgen \
              --bash internal/cli/completion/vmgen.bash \
              --zsh internal/cli/completion/vmgen.zsh \
              --fish internal/cli/completion/vmgen.fish
          '';
          meta = {
            description = "Development environments in small Debian VMs";
            license = pkgs.lib.licenses.asl20;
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
          version = "0.2.0";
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
