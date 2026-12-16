fn main() -> Result<(), Box<dyn std::error::Error>> {
    // Use the bundled protoc so no system install is required.
    std::env::set_var("PROTOC", protoc_bin_vendored::protoc_bin_path()?);
    tonic_prost_build::compile_protos("../proto/deployer.proto")?;
    println!("cargo:rerun-if-changed=../proto/deployer.proto");
    Ok(())
}