// SPDX-License-Identifier: MIT
pragma solidity 0.8.30;

// Reproduce the wallet's pinned runtime with the following command in this directory.
// solc --optimize --optimize-runs 200 --evm-version paris --metadata-hash none --bin --bin-runtime ShanshuiDistribution.sol

interface IBinancePegUSDT {
    function transferFrom(address owner, address to, uint256 amount) external returns (bool);
}

/// @notice BSC only. The caller pays every recipient directly. Any failure rolls back the group.
contract ShanshuiDistribution {
    IBinancePegUSDT private constant TOKEN = IBinancePegUSDT(0x55d398326f99059fF775485246999027B3197955);

    struct Payment {
        address recipient;
        uint256 amount;
    }

    function distribute(Payment[] calldata payments) external {
        require(block.chainid == 56 && payments.length != 0 && payments.length <= 100);
        for (uint256 i; i < payments.length; ++i) {
            Payment calldata payment = payments[i];
            address to = payment.recipient;
            require(to != address(0) && to != address(this) && to != address(TOKEN) && to != msg.sender);
            require(payment.amount > 0 && TOKEN.transferFrom(msg.sender, to, payment.amount));
        }
    }
}
