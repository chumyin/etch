{
  description = "Etch - retained native UI and GPU engine in Go";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";

  outputs =
    { self, nixpkgs }:
    let
      devSystems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      forDevSystems = nixpkgs.lib.genAttrs devSystems;
    in
    {
      devShells = forDevSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
          vulkanPkgs =
            with pkgs;
            [
              vulkan-loader
              vulkan-validation-layers
              shaderc
            ]
            ++ pkgs.lib.optionals pkgs.stdenv.hostPlatform.isDarwin [
              moltenvk
            ];
        in
        {
          default = pkgs.mkShell (
            {
              packages =
                with pkgs;
                [
                  go_1_27
                  gotools
                  golangci-lint
                  gopls
                  nixpkgs-fmt
                  jq
                  bun
                ]
                ++ vulkanPkgs;

              GOTOOLCHAIN = "go1.27.3+auto";
              CGO_ENABLED = "0";
              VK_LAYER_PATH = "${pkgs.vulkan-validation-layers}/share/vulkan/explicit_layer.d";
            }
            // pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isDarwin {
              VK_ICD_FILENAMES = "${pkgs.moltenvk}/share/vulkan/icd.d/MoltenVK_icd.json";
              VULKAN_LIB = "${pkgs.vulkan-loader}/lib/libvulkan.1.dylib";
              DYLD_LIBRARY_PATH = "${pkgs.vulkan-loader}/lib:${pkgs.moltenvk}/lib:${pkgs.vulkan-validation-layers}/lib";
            }
            // pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
              LD_LIBRARY_PATH = pkgs.lib.makeLibraryPath [
                pkgs.vulkan-loader
                pkgs.vulkan-validation-layers
                pkgs.wayland
                pkgs.libxkbcommon
                pkgs.glib
                pkgs.pango
                pkgs.cairo
                pkgs.harfbuzz
                pkgs.fontconfig
              ];
            }
          );
        }
      );

      formatter = forDevSystems (system: nixpkgs.legacyPackages.${system}.nixfmt-tree);
    };
}
